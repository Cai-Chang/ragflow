//go:build e2e

package workspace

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceGovernanceConfigurationAndAccessE2E(t *testing.T) {
	base, password := os.Getenv("WORKSPACE_E2E_URL"), os.Getenv("WORKSPACE_E2E_PASSWORD")
	if base == "" || password == "" {
		t.Skip("set deployed workspace URL and password")
	}
	g := &governanceClient{t: t, base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{Proxy: nil}}, resources: map[string]string{}}
	defer g.client.CloseIdleConnections()
	var login struct {
		Token string `json:"access_token"`
	}
	g.request("POST", "/auth/login", map[string]string{"username": "admin", "password": password}, &login, 200)
	g.token = login.Token
	type choice struct {
		ID, Name, Provider, Instance string
		InstanceID                   string `json:"instance_id"`
		BaseURL                      string `json:"base_url"`
		KeyConfigured                bool   `json:"key_configured"`
		Type                         int
	}
	type view struct {
		Configuration Configuration
		Models        []choice
	}
	var initial view
	g.request("GET", "/admin/configuration", nil, &initial, 200)
	original := initial.Configuration
	defer func() {
		var current view
		g.request("GET", "/admin/configuration", nil, &current, 200)
		original.Revision = current.Configuration.Revision
		g.request("PUT", "/admin/configuration", original, nil, 200)
	}()
	var safe map[string]any
	g.request("GET", "/admin/configuration", nil, &safe, 200)
	raw, _ := json.Marshal(safe)
	g.check("configuration response never exposes an API key field", !strings.Contains(string(raw), `"api_key"`))
	var embedding choice
	for _, m := range initial.Models {
		if m.Type == 2 {
			embedding = m
			break
		}
	}
	if embedding.ID == "" {
		t.Fatal("local embedding required")
	}
	instance := "acceptance-" + time.Now().Format("150405")
	connection := map[string]any{"provider": "OpenAI-API-Compatible", "instance": instance, "name": embedding.Name, "type": "embedding", "base_url": embedding.BaseURL, "api_key": "synthetic-local-only", "max_tokens": 8192}
	g.request("POST", "/admin/model-connections", connection, nil, 204)
	var current view
	g.request("GET", "/admin/configuration", nil, &current, 200)
	var added choice
	for _, m := range current.Models {
		if m.Instance == instance {
			added = m
			break
		}
	}
	g.check("model connection can be created with write-only credential", added.ID != "" && added.KeyConfigured)
	connection["instance"] = instance + "-edited"
	connection["api_key"] = ""
	g.request("PATCH", "/admin/model-connections/"+added.InstanceID, connection, nil, 204)
	g.request("GET", "/admin/configuration", nil, &current, 200)
	preserved := false
	for _, m := range current.Models {
		if m.ID == added.ID {
			preserved = m.KeyConfigured && m.Instance == instance+"-edited"
		}
	}
	g.check("editing a connection preserves omitted credential and model identity", preserved)
	g.request("POST", "/admin/model-test", map[string]string{"id": added.ID, "type": "embedding"}, nil, 200)
	cfg := current.Configuration
	cfg.EmbeddingModel = added.ID
	cfg.TopK = 1
	g.request("PUT", "/admin/configuration", cfg, nil, 200)
	var kb struct{ ID string }
	g.request("POST", "/knowledge-bases", map[string]string{"name": "模型配置验收-" + instance}, &kb, 201)
	g.resources["kb_id"] = kb.ID
	g.resources["embedding_model_id"] = added.ID
	doc, version := g.upload(kb.ID, "配置验收.txt", "配置验收\n合成设备BX-100的额定功耗为88W。\n审批流程为提交申请、主管审批、归档。\n")
	var result struct{ Results []Citation }
	g.request("POST", "/search", map[string]string{"kb_id": kb.ID, "query": "BX-100额定功耗"}, &result, 200)
	g.check("new embedding selection works through native ingestion and Top-K limits retrieval", len(result.Results) == 1 && result.Results[0].VersionID == version)
	g.resources["document_id"] = doc
	testCase := map[string]any{"name": "配置冻结验收", "query": "BX-100额定功耗是多少", "kb_id": kb.ID, "document_id": doc, "expected_chunks": []string{result.Results[0].ChunkID}, "reference": "88W"}
	var ec struct {
		ID       string
		Revision int
	}
	g.request("POST", "/admin/evaluation-cases", testCase, &ec, 200)
	var run struct {
		ID, State     string
		Configuration Configuration
		Details       []struct {
			Reference    string
			CaseRevision int `json:"case_revision"`
		}
	}
	g.request("POST", "/admin/evaluation-runs", map[string]any{"case_ids": []string{ec.ID}}, &run, 201)
	testCase["revision"] = ec.Revision
	testCase["reference"] = "已修改的参考答案"
	g.request("PATCH", "/admin/evaluation-cases/"+ec.ID, testCase, nil, 200)
	for i := 0; i < 60; i++ {
		g.request("GET", "/admin/evaluation-runs/"+run.ID, nil, &run, 200)
		if run.State == "completed" {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("editing evaluation cases cannot change an existing run snapshot", run.State == "completed" && len(run.Details) == 1 && run.Details[0].Reference == "88W" && run.Details[0].CaseRevision == 1 && run.Configuration.TopK == 1)
	g.request("POST", "/admin/evaluation-runs", map[string]any{"case_ids": []string{ec.ID}, "generate_answers": true}, &run, 201)
	g.request("POST", "/admin/evaluation-runs/"+run.ID+"/cancel", nil, nil, 204)
	g.request("GET", "/admin/evaluation-runs/"+run.ID, nil, &run, 200)
	g.check("evaluation cancellation is persisted", run.State == "cancelled")
	userName := "governance-reader-" + time.Now().Format("150405")
	userPassword := fmt.Sprintf("synthetic-%d", time.Now().UnixNano())
	var user struct{ ID string }
	g.request("POST", "/admin/users", map[string]string{"username": userName, "password": userPassword, "role": "employee"}, &user, 201)
	defer func() { g.request("PATCH", "/admin/users/"+user.ID, map[string]bool{"active": false}, nil, 204) }()
	g.request("POST", "/auth/login", map[string]string{"username": userName, "password": userPassword}, &login, 200)
	reader := &governanceClient{t: t, base: g.base, token: login.Token, client: g.client}
	for _, path := range []string{"/admin/configuration", "/admin/tasks", "/admin/trash", "/admin/evaluation-cases", "/admin/evaluation-runs", "/admin/answer-reviews"} {
		reader.request("GET", path, nil, nil, 403)
	}
	reader.request("POST", "/admin/evidence-check", map[string]any{}, nil, 403)
	reader.request("PUT", "/admin/configuration", cfg, nil, 403)
	g.check("employee sessions cannot read or modify governance administration", true)
	g.save()
}
