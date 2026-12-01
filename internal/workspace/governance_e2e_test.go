//go:build e2e

package workspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type governanceClient struct {
	t           *testing.T
	base, token string
	client      *http.Client
	checks      []string
	resources   map[string]string
}

func (g *governanceClient) request(method, path string, input, output any, status int) {
	g.t.Helper()
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			g.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(g.t.Context(), method, g.base+path, body)
	if err != nil {
		g.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.token)
	resp, err := g.client.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	if resp.StatusCode != status {
		g.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, string(data[:min(len(data), 600)]))
	}
	if output != nil {
		if err = json.Unmarshal(data, output); err != nil {
			g.t.Fatal(err)
		}
	}
}
func (g *governanceClient) check(name string, ok bool) {
	g.t.Helper()
	if !ok {
		g.t.Fatal(name)
	}
	g.checks = append(g.checks, name)
	g.t.Log("PASS", name)
	g.save()
}
func (g *governanceClient) save() {
	if report := os.Getenv("WORKSPACE_GOVERNANCE_REPORT"); report != "" {
		data, _ := json.MarshalIndent(map[string]any{"checks": g.checks, "resources": g.resources}, "", "  ")
		if err := os.WriteFile(report, data, 0600); err != nil {
			g.t.Fatal(err)
		}
	}
}
func (g *governanceClient) upload(kb, name, text string) (string, string) {
	g.t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("kb_id", kb)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		g.t.Fatal(err)
	}
	_, _ = part.Write([]byte(text))
	_ = writer.Close()
	req, _ := http.NewRequestWithContext(g.t.Context(), "POST", g.base+"/documents/upload", &buf)
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := g.client.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	var row struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
	}
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		g.t.Fatalf("upload: %d %s", resp.StatusCode, data)
	}
	if json.Unmarshal(data, &row) != nil {
		g.t.Fatal("invalid upload response")
	}
	for i := 0; i < 120; i++ {
		var versions []struct{ Status string }
		g.request("GET", "/documents/"+row.DocumentID+"/versions", nil, &versions, 200)
		if len(versions) > 0 && versions[0].Status == "published" {
			return row.DocumentID, row.VersionID
		}
		if len(versions) > 0 && versions[0].Status == "failed" {
			g.t.Fatal("native ingestion failed")
		}
		time.Sleep(time.Second)
	}
	g.t.Fatal("ingestion timeout")
	return "", ""
}
func (g *governanceClient) tasks(doc string) []Task {
	var rows struct{ Items []Task }
	g.request("GET", "/admin/tasks?limit=100&document_id="+doc, nil, &rows, 200)
	return rows.Items
}
func (g *governanceClient) waitTask(doc, kind, state string) Task {
	g.t.Helper()
	for i := 0; i < 120; i++ {
		for _, task := range g.tasks(doc) {
			if task.Kind == kind && task.State == state {
				return task
			}
			if task.Kind == kind && task.State == "dead" {
				g.t.Fatal("task exhausted:", task.LastError)
			}
		}
		time.Sleep(time.Second)
	}
	g.t.Fatal("task timeout", kind, state)
	return Task{}
}

func TestWorkspaceGovernanceRealServicesE2E(t *testing.T) {
	base, password := os.Getenv("WORKSPACE_E2E_URL"), os.Getenv("WORKSPACE_E2E_PASSWORD")
	if base == "" || password == "" {
		t.Skip("set deployed workspace URL and password")
	}
	g := &governanceClient{t: t, base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 20 * time.Minute, Transport: &http.Transport{Proxy: nil}}, resources: map[string]string{}}
	defer g.client.CloseIdleConnections()
	var login struct {
		Token string `json:"access_token"`
	}
	g.request("POST", "/auth/login", map[string]string{"username": "admin", "password": password}, &login, 200)
	g.token = login.Token
	type configView struct {
		Configuration Configuration `json:"configuration"`
		Models        []struct {
			ID, Name string
			Type     int
		} `json:"models"`
	}
	var view configView
	g.request("GET", "/admin/configuration", nil, &view, 200)
	original := view.Configuration
	defer func() {
		var current configView
		g.request("GET", "/admin/configuration", nil, &current, 200)
		original.Revision = current.Configuration.Revision
		g.request("PUT", "/admin/configuration", original, nil, 200)
	}()
	cfg := original
	cfg.TopK = 5
	cfg.Similarity = 0
	cfg.VectorWeight = 0
	cfg.SemanticValidation = false
	cfg.RetentionDays = 7
	g.request("PUT", "/admin/configuration", cfg, nil, 200)
	g.request("GET", "/admin/configuration", nil, &view, 200)
	g.check("configuration preserves zero weights and disabled validation", view.Configuration.TopK == 5 && view.Configuration.Similarity == 0 && !view.Configuration.SemanticValidation)
	stale := cfg
	stale.Revision = 0
	g.request("PUT", "/admin/configuration", stale, nil, 409)
	invalid := view.Configuration
	invalid.TopK = 201
	g.request("PUT", "/admin/configuration", invalid, nil, 400)
	g.check("configuration rejects invalid bounds and stale revision", true)
	cfg = original
	cfg.Revision = view.Configuration.Revision
	cfg.SemanticValidation = true
	cfg.RetentionDays = 7
	g.request("PUT", "/admin/configuration", cfg, nil, 200)
	g.request("GET", "/admin/configuration", nil, &view, 200)
	cfg = view.Configuration
	for _, m := range view.Models {
		kind := ""
		if m.Type == 1 {
			kind = "chat"
		}
		if m.Type == 2 {
			kind = "embedding"
		}
		if kind != "" {
			var r struct {
				Passed     bool
				Dimensions int
			}
			g.request("POST", "/admin/model-test", map[string]string{"id": m.ID, "type": kind}, &r, 200)
			g.check("real model connection "+kind, r.Passed && (kind != "embedding" || r.Dimensions > 0))
		}
	}
	var kb struct{ ID string }
	g.request("POST", "/knowledge-bases", map[string]string{"name": "治理与长文档验收-" + time.Now().Format("150405"), "description": "自动生成合成资料，非业务文件"}, &kb, 201)
	g.resources["kb_id"] = kb.ID
	g.save()
	doc, version := g.upload(kb.ID, "合成规格.txt", "合成治理验收规格\n型号AX-7285的核心数为32，线程数为64，TDP功耗为190W。\nAX-7285部署流程是先备份配置，再安装向量服务，最后执行检索验收。\n")
	g.resources["document_id"] = doc
	g.resources["version_id"] = version
	g.save()
	g.waitTask(doc, "ingest", "succeeded")
	g.check("durable ingestion task completes against native pipeline", true)
	var chunks struct {
		Items []Citation
		Total int
	}
	g.request("GET", "/documents/"+doc+"/versions/"+version+"/chunks", nil, &chunks, 200)
	g.check("synthetic source has native searchable chunks", len(chunks.Items) > 0)
	cite := chunks.Items[0]
	g.resources["chunk_id"] = cite.ChunkID
	for _, sample := range []struct {
		Text string
		Pass bool
	}{{"型号AX-7285的TDP功耗为190W[1]。", true}, {"型号AX-7285的TDP功耗为225W[1]。", false}, {"型号AX-7285的TDP功耗为190元[1]。", false}, {"型号AX-7285支持量子计算[1]。", false}} {
		var report struct{ Status string }
		g.request("POST", "/admin/evidence-check", map[string]any{"answer": sample.Text, "chunk_ids": []string{cite.ChunkID}}, &report, 200)
		g.check("semantic evidence verdict: "+sample.Text, (report.Status == "passed") == sample.Pass)
	}
	var conversation struct{ ID string }
	g.request("POST", "/conversations", map[string]string{"title": "治理与语义复核验收"}, &conversation, 201)
	var answer struct {
		ID, Answer string
		Citations  []Citation
		Validation struct{ Status string }
	}
	g.request("POST", "/chat/completions", map[string]any{"conversation_id": conversation.ID, "kb_id": kb.ID, "document_id": doc, "query": "型号AX-7285的TDP功耗是多少？"}, &answer, 200)
	g.check("generated answer is independently checked against original evidence", strings.Contains(answer.Answer, "190") && len(answer.Citations) > 0 && answer.Validation.Status == "passed")
	g.resources["message_id"] = answer.ID
	g.request("POST", "/admin/answer-reviews/"+answer.ID, map[string]any{"score": 5, "supported": true, "comment": "自动验收记录：已对照合成原文190W，不代表人工业务验收"}, nil, 201)
	var reviews struct {
		Items []struct {
			ID        string
			Citations []Citation
			Review    *AnswerReview
		}
	}
	g.request("GET", "/admin/answer-reviews?unreviewed=0&limit=100&q=AX-7285", nil, &reviews, 200)
	found := false
	for _, r := range reviews.Items {
		if r.ID == answer.ID && r.Review != nil && r.Review.Score == 5 && len(r.Citations) > 0 {
			found = true
		}
	}
	g.check("review stores score and exposes authorized original citations", found)
	testCase := map[string]any{"name": "AX-7285功耗", "kb_id": kb.ID, "document_id": doc, "query": "AX-7285功耗是多少", "expected_chunks": []string{cite.ChunkID}, "reference": "190W"}
	var ec EvaluationCase
	g.request("POST", "/admin/evaluation-cases", testCase, &ec, 200)
	if ec.ID == "" {
		t.Fatal("missing case ID")
	}
	g.resources["case_id"] = ec.ID
	var run struct {
		ID, State     string
		Configuration Configuration
		Metrics       RankingMetrics
		Details       []struct {
			Reference    string
			CaseRevision int `json:"case_revision"`
		}
	}
	g.request("POST", "/admin/evaluation-runs", map[string]any{"case_ids": []string{ec.ID}}, &run, 201)
	g.resources["run_id"] = run.ID
	for i := 0; i < 90; i++ {
		g.request("GET", "/admin/evaluation-runs/"+run.ID, nil, &run, 200)
		if run.State == "completed" {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("evaluation runs real retrieval and calculates Recall MRR NDCG", run.State == "completed" && run.Metrics.Scored == 1 && run.Metrics.Errors == 0 && run.Metrics.Recall == 1 && run.Metrics.MRR == 1 && run.Metrics.NDCG == 1)
	g.check("evaluation freezes configuration reference and case revision", run.Configuration.Revision == cfg.Revision && len(run.Details) == 1 && run.Details[0].Reference == "190W" && run.Details[0].CaseRevision == 1)
	// Soft deletion withdraws access immediately. Retention permits restoration.
	g.request("DELETE", "/documents/"+doc, nil, nil, 204)
	g.request("GET", "/citations/"+cite.ChunkID, nil, nil, 403)
	g.request("POST", "/admin/trash/"+doc+"/restore", nil, nil, 204)
	g.request("GET", "/citations/"+cite.ChunkID, nil, nil, 200)
	g.check("soft deletion immediately revokes access and retention restore succeeds", true)
	// All text below is synthetic. Every batch, including the last section, must be read.
	var long strings.Builder
	long.WriteString("合成长文档验收手册\n开篇项目代号为青鹭，启动步骤必须先备份配置。\n")
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&long, "\n第%d节 运行维护规范\n%s\n", i, strings.Repeat("本系统使用文档解析、向量检索与权限校验。每次发布先做健康检查，保存检索日志并安排人工复核。", 5))
	}
	long.WriteString("\n终篇特别规定：项目回滚窗口为47分钟；恢复顺序为数据库、对象存储、检索索引。\n")
	g.check("long-document fixture exceeds old 32000-character packing limit", len([]rune(long.String())) > 32000)
	longDoc, longVersion := g.upload(kb.ID, "合成长文档.txt", long.String())
	g.resources["long_document_id"] = longDoc
	g.resources["long_version_id"] = longVersion
	g.save()
	query := "请完整总结这份合成长文档，包含开篇项目代号、启动步骤和终篇回滚窗口及恢复顺序。"
	var summary struct {
		Answer    string
		Citations []Citation
		Analysis  struct {
			Chunks, Batches, Processed int
			CacheHits                  int `json:"cache_hits"`
			Complete                   bool
		}
		Validation struct{ Status string }
	}
	askSummary := func() {
		g.request("POST", "/chat/completions", map[string]any{"conversation_id": conversation.ID, "kb_id": kb.ID, "document_id": longDoc, "query": query}, &summary, 200)
	}
	askSummary()
	g.check("full summary processes every batch and retains distant facts", summary.Analysis.Complete && summary.Analysis.Processed == summary.Analysis.Batches && summary.Analysis.Batches > 5 && strings.Contains(summary.Answer, "青鹭") && strings.Contains(summary.Answer, "47") && summary.Validation.Status == "passed")
	askSummary()
	g.check("repeated long summary resumes from checked batch memos", summary.Analysis.CacheHits == summary.Analysis.Batches && summary.Analysis.Complete)
	// Optional externally orchestrated object-storage outage. The test never touches
	// business documents; synchronization files contain IDs and phases, no secrets.
	if dir := os.Getenv("WORKSPACE_GOVERNANCE_FAULT_DIR"); dir != "" {
		g.request("DELETE", "/documents/"+doc, nil, nil, 204)
		g.save()
		_ = os.WriteFile(filepath.Join(dir, "ready"), []byte(doc), 0600)
		waitSignal := func(name string) {
			for i := 0; i < 180; i++ {
				if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
					return
				}
				time.Sleep(time.Second)
			}
			t.Fatal("fault orchestration timed out", name)
		}
		waitSignal("storage-down")
		g.request("POST", "/admin/trash/"+doc+"/purge", nil, nil, 204)
		retried := false
		for i := 0; i < 150; i++ {
			for _, task := range g.tasks(doc) {
				if task.Kind == "purge" && task.Attempts > 0 {
					retried = true
				}
			}
			if retried {
				break
			}
			time.Sleep(time.Second)
		}
		g.check("storage outage leaves durable retry instead of false success", retried)
		g.request("POST", "/admin/trash/"+doc+"/restore", nil, nil, 400)
		_ = os.WriteFile(filepath.Join(dir, "retry-observed"), []byte("ready"), 0600)
		waitSignal("storage-restored")
		g.waitTask(doc, "purge", "succeeded")
		g.request("GET", "/citations/"+cite.ChunkID, nil, nil, 403)
		g.check("purge resumes after storage and API restart", true)
	} else {
		g.request("DELETE", "/documents/"+doc, nil, nil, 204)
		g.request("POST", "/admin/trash/"+doc+"/purge", nil, nil, 204)
		g.waitTask(doc, "purge", "succeeded")
		g.check("physical purge completes through durable compensation task", true)
	}
	g.save()
}
