//go:build e2e

package workspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// This suite exercises the real deployed API, CPU classifiers, RAGFlow retriever
// and configured model. It is opt-in and never runs as a unit test.
func TestWorkspaceIntentRealConversationE2E(t *testing.T) {
	base := os.Getenv("WORKSPACE_E2E_URL")
	password := os.Getenv("WORKSPACE_E2E_PASSWORD")
	if base == "" || password == "" {
		t.Skip("set WORKSPACE_E2E_URL and WORKSPACE_E2E_PASSWORD for deployed-model tests")
	}
	client := &http.Client{Timeout: 150 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	token := ""
	request := func(method, path string, input, output any) {
		t.Helper()
		var body io.Reader
		if input != nil {
			data, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, strings.TrimRight(base, "/")+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			data, _ := io.ReadAll(io.LimitReader(response.Body, 1000))
			t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, data)
		}
		if output != nil {
			if text, ok := output.(*string); ok {
				data, _ := io.ReadAll(response.Body)
				*text = string(data)
			} else if err = json.NewDecoder(response.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		}
	}
	var login struct {
		AccessToken string `json:"access_token"`
	}
	request("POST", "/auth/login", map[string]string{"username": "admin", "password": password}, &login)
	token = login.AccessToken
	var libraries []struct{ ID, Name string }
	request("GET", "/knowledge-bases", nil, &libraries)
	kb := ""
	for _, library := range libraries {
		if library.Name == "本地启动验证-海光手册" {
			kb = library.ID
		}
	}
	if kb == "" {
		t.Fatal("authorized 海光 training dataset is required")
	}
	newConversation := func() string {
		var row struct{ ID string }
		request("POST", "/conversations", map[string]string{"title": "意图与上下文回归"}, &row)
		return row.ID
	}
	type reply struct {
		ID        string     `json:"id"`
		Answer    string     `json:"answer"`
		Citations []Citation `json:"citations"`
		Routing   Routing    `json:"routing"`
	}
	records := []map[string]any{}
	ask := func(conversation, query string) reply {
		t.Helper()
		var result reply
		request("POST", "/chat/completions", map[string]any{"conversation_id": conversation, "kb_id": kb, "query": query}, &result)
		if err := result.Routing.Validate(); err != nil {
			t.Fatal(err)
		}
		records = append(records, map[string]any{"query": query, "answer": result.Answer, "routing": result.Routing, "source_count": len(result.Citations), "message_id": result.ID})
		if report := os.Getenv("WORKSPACE_E2E_REPORT"); report != "" {
			data, _ := json.MarshalIndent(records, "", "  ")
			if err := os.WriteFile(report, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%s => layer=%s context=%s rewritten=%s answer=%s", query, result.Routing.Layer, result.Routing.ContextMode, result.Routing.Decision.Query, result.Answer)
		return result
	}
	requireModels := func(t *testing.T, r reply) {
		t.Helper()
		for _, number := range []string{"7291", "7285", "7265", "7255", "5285", "5231", "3285", "3235"} {
			if !strings.Contains(r.Answer, number) {
				t.Fatalf("missing model %s: %s", number, r.Answer)
			}
		}
		if r.Routing.RetrievalMode != "enumerate" || len(r.Citations) == 0 {
			t.Fatal("enumeration must use source evidence")
		}
	}
	t.Run("screenshot_sequence", func(t *testing.T) {
		conversation := newConversation()
		first := ask(conversation, "海光7285型号处理器的参数特性有哪些")
		if !strings.Contains(first.Answer, "190") {
			t.Fatal("7285 TDP missing", first.Answer)
		}
		identity := ask(conversation, "你是？")
		if identity.Routing.Decision.Intent != "identity" || !strings.Contains(identity.Answer, "我是企业知识助手") || len(identity.Citations) != 0 {
			t.Fatal(identity)
		}
		enumeration := ask(conversation, "告诉我海光处理器有哪些型号")
		requireModels(t, enumeration)
		if enumeration.Routing.ContextMode != "independent" || enumeration.Routing.Decision.Query != "告诉我海光处理器有哪些型号" {
			t.Fatal("explicit new query inherited history")
		}
		request("PUT", "/admin/intent-decisions/"+enumeration.ID+"/review", map[string]string{"intent": "question"}, nil)
		var training string
		request("GET", "/admin/intent-training-data", nil, &training)
		if !strings.Contains(training, "告诉我海光处理器有哪些型号") {
			t.Fatal("reviewed sample not exported")
		}
	})
	t.Run("pronoun_and_model_replacement", func(t *testing.T) {
		conversation := newConversation()
		ask(conversation, "海光7285处理器有多少核心？")
		ask(conversation, "你是谁？")
		followup := ask(conversation, "它的线程数呢")
		if followup.Routing.ContextMode != "followup" || !strings.Contains(followup.Routing.Decision.Query, "7285") || !strings.Contains(followup.Answer, "64") || len(followup.Routing.ContextVersions) == 0 {
			t.Fatal(followup)
		}
		changed := ask(conversation, "海光7291处理器的核心数是多少？")
		if changed.Routing.ContextMode != "independent" || strings.Contains(changed.Routing.Decision.Query, "7285") {
			t.Fatal(changed)
		}
		power := ask(conversation, "它的功耗呢")
		if !strings.Contains(power.Routing.Decision.Query, "7291") || !strings.Contains(power.Answer, "225") {
			t.Fatal(power)
		}
		replaced := ask(conversation, "那7285呢")
		if !strings.Contains(replaced.Routing.Decision.Query, "7285") || !strings.Contains(replaced.Answer, "190") {
			t.Fatal(replaced)
		}
		unrelated := ask(conversation, "国内差旅住宿标准是什么？")
		if unrelated.Answer != "当前知识库中没有找到足够的证据。请补充关键词、制度编号或适用范围。" || len(unrelated.Citations) != 0 {
			t.Fatal(unrelated)
		}
		reset := ask(conversation, "它呢")
		if reset.Routing.Decision.Intent != "clarify" {
			t.Fatal("unanswered new topic must clear older product focus", reset.Routing)
		}
	})
	t.Run("ambiguous_referent", func(t *testing.T) {
		cold := ask(newConversation(), "它的线程数呢")
		if cold.Routing.Decision.Intent != "clarify" || len(cold.Citations) != 0 {
			t.Fatal(cold)
		}
		conversation := newConversation()
		requireModels(t, ask(conversation, "海光处理器有哪些型号？"))
		ambiguous := ask(conversation, "它的功耗呢")
		if ambiguous.Routing.Decision.Intent != "clarify" {
			t.Fatal("multiple models must not be silently reduced to one", ambiguous)
		}
	})
	t.Run("LLM_funnel_and_audit", func(t *testing.T) {
		result := ask(newConversation(), "请列出海光处理器型号，同时说明如何选择文档版本进行比较。")
		if result.Routing.Layer != "llm" {
			t.Fatal("multiple-task request must reach LLM funnel", result.Routing)
		}
		stages := map[string]bool{}
		for _, step := range result.Routing.Steps {
			stages[step.Stage] = true
		}
		for _, stage := range []string{"rewrite_query", "intent_rules", "intent_embedding", "intent_setfit", "intent_rag_evidence", "intent_llm"} {
			if !stages[stage] {
				t.Fatal("missing stage", stage)
			}
		}
		var rows struct {
			Total int               `json:"total"`
			Items []json.RawMessage `json:"items"`
		}
		request("GET", "/admin/intent-decisions?limit=20", nil, &rows)
		if rows.Total == 0 || len(rows.Items) == 0 {
			t.Fatal("routing log absent")
		}
	})
	t.Run("embedding_short_circuit", func(t *testing.T) {
		result := ask(newConversation(), "出差住宿可以报销多少钱")
		if result.Routing.Layer != "embedding" || result.Routing.Decision.Intent != "question" {
			t.Fatal("known seed must exercise embedding short circuit", result.Routing)
		}
		for _, step := range result.Routing.Steps {
			if step.Stage == "intent_llm" || step.Stage == "intent_setfit" {
				t.Fatal("high confidence embedding should not enter later classifier stages")
			}
		}
	})
	t.Log(fmt.Sprintf("Recorded %d real-model replies", len(records)))
}
