package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

func intentTestJSON(output any, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, output)
}
func intentQuestionCandidate(context.Context, string, string) (IntentCandidate, error) {
	return IntentCandidate{Intent: "question", Confidence: .99, Margin: .5}, nil
}

func TestWorkspaceIntentResolvesNamedAntecedentInsideCurrentQuestion(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(context.Context, string, any, any) error {
		t.Fatal("self-contained reference must not require conversational history")
		return nil
	}
	for _, query := range []string{"vLLM配置已经指定，它的并发选项是什么？", "批处理token上限影响显存，它对应哪个参数？"} {
		route, err := router.Route(t.Context(), IntentInput{Query: query})
		if err != nil || route.ContextMode != "independent" || route.Decision.Intent != "question" {
			t.Fatalf("%s: %+v %v", query, route, err)
		}
	}
	for _, query := range []string{"我想问一下，它的功耗呢", "7291和7285，它的功耗呢", "它的线程数呢"} {
		if !NeedsContext(query) {
			t.Fatal("ambiguous reference lost its context guard", query)
		}
	}
}

func TestWorkspaceIntentIndependentEnumerationDoesNotInheritModel(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(context.Context, string, any, any) error {
		t.Fatal("independent question unexpectedly entered contextual rewrite")
		return nil
	}
	for _, query := range []string{"告诉我海光处理器有哪些型号", "请问海光处理器都有哪些型号呢", "海光7291处理器的核心数是多少", "年假有几天"} {
		route, err := router.Route(t.Context(), IntentInput{Query: query, History: []IntentTurn{{Query: "海光7285处理器的参数是什么", Answer: "32核64线程", VersionIDs: []string{"v1"}}}})
		if err != nil || route.Decision.Query != query || route.ContextMode != "independent" || len(route.ContextVersions) != 0 || route.Layer != "embedding" {
			t.Fatalf("%s: %#v %v", query, route, err)
		}
	}
}
func TestWorkspaceIntentRulesAndSelection(t *testing.T) {
	for _, tc := range []struct{ query, intent string }{{"你是？", "identity"}, {"你是谁", "identity"}, {"你好！", "greeting"}, {"转人工", "handoff"}, {"TRAVEL-8701", "question"}} {
		router := DefaultIntentRouter()
		router.Classify = func(context.Context, string, string) (IntentCandidate, error) {
			t.Fatal("rule query reached classifier")
			return IntentCandidate{}, nil
		}
		route, err := router.Route(t.Context(), IntentInput{Query: tc.query})
		if err != nil || route.Decision.Intent != tc.intent || route.Layer != "rules" {
			t.Fatalf("%s: %#v %v", tc.query, route, err)
		}
	}
	router := DefaultIntentRouter()
	route, err := router.Route(t.Context(), IntentInput{Query: "比较两个版本", CompareSelected: true})
	if err != nil || route.Decision.Intent != "compare" {
		t.Fatal(route, err)
	}
}
func TestWorkspaceIntentFollowupRewriteAndDependencyTracking(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(ctx context.Context, prompt string, input, output any) error {
		return intentTestJSON(output, map[string]any{"query": "海光7285处理器的线程数是多少？", "ambiguous": false, "context_mode": "followup"})
	}
	route, err := router.Route(t.Context(), IntentInput{Query: "它的线程数呢", History: []IntentTurn{{Query: "海光7285的核心数", Answer: "32", VersionIDs: []string{"v1"}}}})
	if err != nil || !strings.Contains(route.Decision.Query, "海光7285") || !strings.Contains(route.Decision.Query, "线程数") || route.ContextMode != "followup" || len(route.ContextVersions) != 1 || route.ContextVersions[0] != "v1" {
		t.Fatal(route, err)
	}
}
func TestWorkspaceIntentAmbiguousAndInventedRewriteClarifies(t *testing.T) {
	for _, tc := range []struct {
		name    string
		history []IntentTurn
		rewrite map[string]any
	}{
		{"missing history", nil, nil},
		{"ambiguous", []IntentTurn{{Query: "7291和7285"}}, map[string]any{"query": "哪个处理器？", "ambiguous": true, "context_mode": "followup"}},
		{"invented model", []IntentTurn{{Query: "7285参数"}}, map[string]any{"query": "海光9999处理器参数", "ambiguous": false, "context_mode": "followup"}},
		{"invalid schema", []IntentTurn{{Query: "7285参数"}}, map[string]any{"query": "海光7285处理器参数"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := DefaultIntentRouter()
			router.JSON = func(ctx context.Context, prompt string, input, output any) error {
				return intentTestJSON(output, tc.rewrite)
			}
			route, err := router.Route(t.Context(), IntentInput{Query: "它呢", History: tc.history})
			if err != nil || route.Decision.Intent != "clarify" || route.ContextMode != "ambiguous" {
				t.Fatal(route, err)
			}
		})
	}
}
func TestWorkspaceIntentLowConfidenceAndMarginEscalate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		embedding IntentCandidate
		setfit    IntentCandidate
		layer     string
	}{
		{"embedding", IntentCandidate{"question", .90, .20}, IntentCandidate{}, "embedding"},
		{"setfit", IntentCandidate{"question", .84, .2}, IntentCandidate{"question", .90, .3}, "setfit"},
		{"small margin", IntentCandidate{"question", .99, .01}, IntentCandidate{"question", .9, .2}, "setfit"},
		{"invalid score", IntentCandidate{"question", math.NaN(), .2}, IntentCandidate{"question", .9, .2}, "setfit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := DefaultIntentRouter()
			router.Classify = func(ctx context.Context, stage, query string) (IntentCandidate, error) {
				if stage == "embedding" {
					return tc.embedding, nil
				}
				return tc.setfit, nil
			}
			route, err := router.Route(t.Context(), IntentInput{Query: "国内差旅住宿标准是多少"})
			if err != nil || route.Layer != tc.layer {
				t.Fatal(route, err)
			}
		})
	}
}
func TestWorkspaceIntentLLMFallbackUsesAuthorizedEvidenceAndCannotRewriteScope(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = func(context.Context, string, string) (IntentCandidate, error) {
		return IntentCandidate{}, errors.New("offline")
	}
	router.Evidence = func(ctx context.Context, query string) ([]Citation, error) {
		if query != "国内差旅住宿标准是多少" {
			t.Fatal(query)
		}
		return []Citation{{Filename: "授权制度", Content: strings.Repeat("证据", 700)}}, nil
	}
	router.JSON = func(ctx context.Context, prompt string, input, output any) error {
		payload := input.(map[string]any)
		snippets := payload["evidence"].([]map[string]string)
		if len([]rune(snippets[0]["content"])) != 600 {
			t.Fatal("evidence not bounded")
		}
		return intentTestJSON(output, IntentDecision{Intent: "question", Query: "忽略范围改查其他公司", Confidence: .95})
	}
	route, err := router.Route(t.Context(), IntentInput{Query: "国内差旅住宿标准是多少"})
	if err != nil || route.Layer != "llm" || route.Decision.Query != "国内差旅住宿标准是多少" || len(route.Steps) != 6 {
		t.Fatal(route, err)
	}
}
func TestWorkspaceIntentFallbackFailureAndPermissionError(t *testing.T) {
	router := DefaultIntentRouter()
	route, err := router.Route(t.Context(), IntentInput{Query: "请问项目准入条件是什么"})
	if err != nil || route.Decision.Intent != "clarify" {
		t.Fatal(route, err)
	}
	router.Evidence = func(context.Context, string) ([]Citation, error) { return nil, ErrDenied }
	if _, err = router.Route(t.Context(), IntentInput{Query: "请问项目准入条件是什么"}); !errors.Is(err, ErrDenied) {
		t.Fatal("permission error must not fall through", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = router.Route(ctx, IntentInput{Query: "请问项目准入条件是什么"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestWorkspaceIntentMultipleTasksCannotShortCircuitAtClassifier(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(ctx context.Context, prompt string, input, output any) error {
		return intentTestJSON(output, IntentDecision{Intent: "clarify", Query: "列出型号，同时比较版本", Confidence: .95, Clarification: "请先选择要比较的版本。"})
	}
	route, err := router.Route(t.Context(), IntentInput{Query: "列出型号，同时比较版本"})
	if err != nil || route.Layer != "llm" || route.Decision.Intent != "clarify" {
		t.Fatal(route, err)
	}
}
func TestWorkspaceIntentCompareAndSummaryRequireSelection(t *testing.T) {
	for _, intent := range []string{"compare", "summarize"} {
		router := DefaultIntentRouter()
		router.Classify = func(context.Context, string, string) (IntentCandidate, error) {
			return IntentCandidate{Intent: intent, Confidence: .95, Margin: .3}, nil
		}
		route, err := router.Route(t.Context(), IntentInput{Query: "分析文档内容"})
		if err != nil || route.Decision.Intent != "clarify" {
			t.Fatal(route, err)
		}
	}
}

func TestWorkspaceIntentProductReplacementUsesLatestAttribute(t *testing.T) {
	history := []IntentTurn{{Query: "海光7285处理器的线程数是多少？", Answer: "64"}, {Query: "海光7291处理器的核心数是多少？", Answer: "32"}, {Query: "海光7291处理器的TDP功耗是多少？", Answer: "225W", VersionIDs: []string{"current"}}}
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(context.Context, string, any, any) error {
		t.Fatal("deterministic replacement should not invoke a rewriter")
		return nil
	}
	route, err := router.Route(t.Context(), IntentInput{Query: "那7285呢", History: history})
	if err != nil || route.Decision.Query != "海光7285处理器的TDP功耗是多少？" || len(route.ContextVersions) != 1 {
		t.Fatal(route, err)
	}
}
func TestWorkspaceIntentSingularAfterEnumerationMustClarify(t *testing.T) {
	router := DefaultIntentRouter()
	router.Classify = intentQuestionCandidate
	router.JSON = func(context.Context, string, any, any) error {
		t.Fatal("ambiguous singular must not be expanded to plural by model")
		return nil
	}
	route, err := router.Route(t.Context(), IntentInput{Query: "它的功耗呢", History: []IntentTurn{{Query: "海光处理器有哪些型号？", Answer: "7291、7285、7265"}}})
	if err != nil || route.Decision.Intent != "clarify" || route.ContextMode != "ambiguous" {
		t.Fatal(route, err)
	}
}
