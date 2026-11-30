package service

import (
	"context"
	"testing"

	"ragflow/internal/entity"
)

func TestKnowledgeGreetingPreservesBusinessRequests(t *testing.T) {
	for _, query := range []string{"你好", " 您好！ ", "HELLO!", "早上好"} {
		if !knowledgeGreeting(query) {
			t.Errorf("expected greeting for %q", query)
		}
	}
	for _, query := range []string{"你好，海光7291有多少线程？", "hello，请总结文档", "", "比较新旧版本"} {
		if knowledgeGreeting(query) {
			t.Errorf("business query was treated as greeting: %q", query)
		}
	}
}

func TestKnowledgePolicyReplySupportsBothStreamingAndFinalConsumers(t *testing.T) {
	var results []AsyncChatResult
	for result := range knowledgePolicyReply(enterpriseNoEvidence) {
		results = append(results, result)
	}
	if len(results) != 2 || results[0].Final || !results[1].Final {
		t.Fatal("expected an answer event followed by a final event")
	}
	for _, result := range results {
		if result.Answer != enterpriseNoEvidence || len(result.Reference) != 0 {
			t.Fatal("unexpected answer or references")
		}
	}
}

func TestKnowledgePolicyFlagValidation(t *testing.T) {
	for _, value := range []interface{}{true, false} {
		if err := validatePromptConfigParameters(map[string]interface{}{"knowledge_only": value}); err != nil {
			t.Fatalf("boolean rejected: %v", err)
		}
	}
	for _, value := range []interface{}{"true", 1, nil} {
		if err := validatePromptConfigParameters(map[string]interface{}{"knowledge_only": value}); err == nil {
			t.Errorf("non-boolean accepted: %v", value)
		}
	}
}

func TestKnowledgePolicyRunsThroughChatEntryWithoutModelDependencies(t *testing.T) {
	chat := &entity.Chat{PromptConfig: entity.JSONMap{"knowledge_only": true}}
	for _, test := range []struct {
		query string
		want  string
	}{
		{"你好！", enterpriseGreeting},
		{"你好，请问报销要求是什么？", enterpriseNoEvidence},
	} {
		pipeline := &ChatPipelineService{}
		results, err := pipeline.AsyncChat(context.Background(), chat,
			[]map[string]interface{}{{"role": "user", "content": test.query}}, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		var final AsyncChatResult
		for result := range results {
			final = result
		}
		if !final.Final || final.Answer != test.want {
			t.Fatalf("unexpected final answer for %q: %#v", test.query, final)
		}
	}
}
