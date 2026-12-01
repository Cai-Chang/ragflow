//go:build e2e

package workspace

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestWorkspaceOperationalRecoveryE2E(t *testing.T) {
	base, password, signals := os.Getenv("WORKSPACE_E2E_URL"), os.Getenv("WORKSPACE_E2E_PASSWORD"), os.Getenv("WORKSPACE_OPERATIONS_SIGNALS")
	if base == "" || password == "" || signals == "" {
		t.Skip("requires real services and external restart/orphan coordinator")
	}
	g := &governanceClient{t: t, base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 20 * time.Minute, Transport: &http.Transport{Proxy: nil}}, resources: map[string]string{}}
	defer g.client.CloseIdleConnections()
	var login struct {
		Token string `json:"access_token"`
	}
	g.request("POST", "/auth/login", map[string]string{"username": "admin", "password": password}, &login, 200)
	g.token = login.Token
	signal := func(name string) {
		if err := os.WriteFile(filepath.Join(signals, name), []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	waitSignal := func(name string) {
		t.Helper()
		for i := 0; i < 180; i++ {
			if _, err := os.Stat(filepath.Join(signals, name)); err == nil {
				return
			}
			time.Sleep(time.Second)
		}
		t.Fatal("coordinator signal timeout", name)
	}
	var kb struct{ ID string }
	g.request("POST", "/knowledge-bases", map[string]string{"name": "任务恢复与孤儿保护-" + time.Now().Format("150405")}, &kb, 201)
	g.resources["kb_id"] = kb.ID
	orphanDoc, orphanVersion := g.upload(kb.ID, "上传中断模拟.txt", "仅用于验收的合成数据：部署代号是白鹭，额定功耗为88W。")
	protectedDoc, protectedVersion := g.upload(kb.ID, "有效引用保护.txt", "仅用于验收的合成数据：此文档仍有有效版本，不能被孤儿扫描删除。")
	g.resources["orphan_document_id"] = orphanDoc
	g.resources["orphan_version_id"] = orphanVersion
	g.resources["protected_document_id"] = protectedDoc
	g.resources["protected_version_id"] = protectedVersion
	var intents struct{ Items []UploadIntent }
	g.request("GET", "/admin/orphan-scans?limit=100", nil, &intents, 200)
	for _, row := range intents.Items {
		if row.NativeID == orphanVersion {
			g.resources["orphan_intent_id"] = row.ID
		}
		if row.NativeID == protectedVersion {
			g.resources["protected_intent_id"] = row.ID
		}
	}
	g.check("every successful upload has a committed durable intent", g.resources["orphan_intent_id"] != "" && g.resources["protected_intent_id"] != "")
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	ghostID := hex.EncodeToString(random)
	key := "eka-upload-" + ghostID + "/ghost.txt"
	s3, err := minio.New("minio:9000", &minio.Options{Creds: credentials.NewStaticV4("ragflow", os.Getenv("RF_S3_PASSWORD"), ""), Secure: false})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("synthetic object left before native SQL insert")
	if _, err = s3.PutObject(t.Context(), kb.ID, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{}); err != nil {
		t.Fatal("create synthetic ghost object", err)
	}
	g.resources["ghost_intent_id"] = ghostID
	g.resources["ghost_key"] = key
	g.save()
	signal("orphan-ready")
	waitSignal("orphan-injected")
	g.request("POST", "/admin/orphan-scans", nil, nil, 204)
	cleaned := map[string]bool{}
	for i := 0; i < 90; i++ {
		g.request("GET", "/admin/orphan-scans?limit=100", nil, &intents, 200)
		for _, row := range intents.Items {
			if row.State == "cleaned" {
				cleaned[row.ID] = true
			}
		}
		if cleaned[ghostID] && cleaned[g.resources["orphan_intent_id"]] {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("scanner compensates native upload without workspace transaction", cleaned[g.resources["orphan_intent_id"]])
	_, err = s3.StatObject(t.Context(), kb.ID, key, minio.StatObjectOptions{})
	code := minio.ToErrorResponse(err).Code
	g.check("blob without native SQL is reclaimed through its exclusive intent prefix", code == "NoSuchKey" || code == "NoSuchObject")
	g.request("GET", "/documents/"+protectedDoc+"/versions/"+protectedVersion+"/file", nil, nil, 200)
	g.check("mapped published source survives erroneous orphan classification", true)
	var alert TaskAlert
	for i := 0; i < 60; i++ {
		var result struct{ Items []TaskAlert }
		g.request("GET", "/admin/task-alerts?limit=100", nil, &result, 200)
		for _, item := range result.Items {
			for _, task := range g.tasks("") {
				if task.ID == item.TaskID && task.Kind == "orphan" && strings.Contains(task.LastError, "已关联版本") {
					alert = item
				}
			}
		}
		if alert.ID != "" {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("repeated protected cleanup failure creates a durable alert", alert.ID != "" && alert.State == "firing")
	g.request("POST", "/admin/task-alerts/"+alert.ID+"/ack", nil, nil, 204)
	g.resources["alert_id"] = alert.ID
	g.save()
	signal("task-alert-firing")
	waitSignal("protected-cleared")
	var alerts struct{ Items []TaskAlert }
	g.request("GET", "/admin/task-alerts?history=1&limit=100", nil, &alerts, 200)
	resolved := false
	for _, item := range alerts.Items {
		if item.ID == alert.ID {
			resolved = item.State == "resolved" && item.Acknowledged
		}
	}
	g.check("acknowledgement and alert recovery retain audit history", resolved)
	// Full original text for these tasks is synthetic, never private training files.
	corpusData, err := os.ReadFile(os.Getenv("WORKSPACE_GOVERNANCE_CORPUS"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct{ Resources map[string]string }
	if json.Unmarshal(corpusData, &corpus) != nil {
		t.Fatal("invalid synthetic corpus manifest")
	}
	longDoc, longKB := corpus.Resources["long_document_id"], corpus.Resources["kb_id"]
	var conversation struct{ ID string }
	g.request("POST", "/conversations", map[string]string{"title": "持久化总结恢复验收"}, &conversation, 201)
	ids := []string{}
	defer func() {
		for _, id := range ids {
			req, _ := http.NewRequest("POST", g.base+"/agent-runs/"+id+"/cancel", nil)
			req.Header.Set("Authorization", "Bearer "+g.token)
			resp, err := g.client.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}
	}()
	// Disconnect at a real second-batch progress event after the first memo is durable.
	startSummary := func(query string) string {
		input, _ := json.Marshal(map[string]any{"conversation_id": conversation.ID, "kb_id": longKB, "document_id": longDoc, "query": query, "stream": true})
		req, _ := http.NewRequestWithContext(t.Context(), "POST", g.base+"/chat/completions", bytes.NewReader(input))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+g.token)
		resp, err := g.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal("summary stream HTTP", resp.StatusCode)
		}
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		event, id := "", ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				event = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "data: ") {
				var data struct{ ID, Text, Message string }
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data) != nil {
					continue
				}
				if event == "message_start" {
					id = data.ID
				}
				if event == "error" {
					t.Fatal("summary stream error", data.Message)
				}
				if event == "status" && strings.Contains(data.Text, "第2/") {
					return id
				}
			}
		}
		t.Fatal("summary did not expose a durable first-batch checkpoint", scanner.Err())
		return ""
	}
	getRun := func(id string) SummaryRun {
		var rows []SummaryRun
		g.request("GET", "/summary-runs?conversation_id="+conversation.ID, nil, &rows, 200)
		for _, r := range rows {
			if r.ID == id {
				return r
			}
		}
		t.Fatal("summary run missing")
		return SummaryRun{}
	}
	waitRun := func(id, state string) {
		t.Helper()
		for i := 0; i < 420; i++ {
			run := getRun(id)
			if run.State == state {
				return
			}
			if run.State == "failed" {
				t.Fatal("summary failed", run.Progress)
			}
			time.Sleep(time.Second)
		}
		t.Fatal("summary state timeout", state)
	}
	checkResult := func(id string) {
		var messages []struct {
			ID       string
			Answer   string
			Analysis struct {
				Complete  bool
				CacheHits int `json:"cache_hits"`
			}
		}
		g.request("GET", "/conversations/"+conversation.ID+"/messages", nil, &messages, 200)
		count := 0
		for _, m := range messages {
			if m.ID == id {
				count++
				g.check("resumed summary reuses persisted batches and keeps distant evidence", m.Analysis.Complete && m.Analysis.CacheHits > 0 && strings.Contains(m.Answer, "47") && strings.Contains(m.Answer, "青鹭"))
			}
		}
		g.check("summary completion writes exactly one message", count == 1)
	}
	query := "请完整总结这份合成长文档，包含项目代号、启动步骤与回滚窗口。持久化验收" + time.Now().Format("150405")
	first := startSummary(query)
	ids = append(ids, first)
	g.request("POST", "/agent-runs/"+first+"/cancel", nil, nil, 204)
	waitRun(first, "cancelled")
	run := getRun(first)
	for i := 0; i < 15; i++ {
		settled := false
		for _, task := range g.tasks("") {
			if task.ID == run.TaskID && task.State == "cancelled" {
				settled = true
			}
		}
		if settled {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("cancellation is durable and stops the background summary", getRun(first).State == "cancelled")
	g.resources["cancelled_summary_id"] = first
	g.save()
	signal("summary-cancelled")
	waitSignal("cancel-restart-complete")
	g.request("POST", "/summary-runs/"+first+"/resume", nil, nil, 204)
	waitRun(first, "completed")
	checkResult(first)
	second := startSummary(query + "，再验证自动接管。")
	ids = append(ids, second)
	g.resources["interrupted_summary_id"] = second
	g.save()
	signal("summary-running")
	waitSignal("running-restart-complete")
	waitRun(second, "completed")
	checkResult(second)
	g.check("expired task lease automatically resumes after API process restart", true)
	// Evaluation cancellation interrupts its active model call, then resumes the
	// frozen case list instead of creating a new evaluation version.
	var ec struct{ ID string }
	g.request("POST", "/admin/evaluation-cases", map[string]any{"name": "取消恢复验收", "query": query, "kb_id": longKB, "document_id": longDoc}, &ec, 200)
	var eval struct{ ID, State string }
	g.request("POST", "/admin/evaluation-runs", map[string]any{"case_ids": []string{ec.ID}, "generate_answers": true}, &eval, 201)
	for i := 0; i < 20; i++ {
		g.request("GET", "/admin/evaluation-runs/"+eval.ID, nil, &eval, 200)
		if eval.State == "running" {
			break
		}
		time.Sleep(time.Second)
	}
	g.request("POST", "/admin/evaluation-runs/"+eval.ID+"/cancel", nil, nil, 204)
	var evalTask Task
	for i := 0; i < 15; i++ {
		for _, task := range g.tasks("") {
			if task.Kind == "evaluation" {
				evalTask = task
				break
			}
		}
		if evalTask.State == "cancelled" {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("evaluation cancellation stops its leased worker", evalTask.State == "cancelled")
	g.request("POST", "/admin/evaluation-runs/"+eval.ID+"/resume", nil, nil, 204)
	for i := 0; i < 240; i++ {
		g.request("GET", "/admin/evaluation-runs/"+eval.ID, nil, &eval, 200)
		if eval.State == "completed" {
			break
		}
		time.Sleep(time.Second)
	}
	g.check("evaluation resumes its original frozen run", eval.State == "completed")
	g.save()
}
