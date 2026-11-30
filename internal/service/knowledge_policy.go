package service

import (
	"strings"
	"unicode"
)

const enterpriseNoEvidence = "当前知识库中没有找到足够的证据。请补充关键词、制度编号或适用范围。"
const enterpriseGreeting = "你好！我是企业知识助手，可以帮你查询制度、总结资料或比较文档版本。你想了解什么？"

// knowledgeGreeting only matches a whole greeting, preserving mixed business questions.
func knowledgeGreeting(query string) bool {
	text := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("，。！？、,.!?~～", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, query)
	switch text {
	case "你好", "您好", "你好呀", "你好啊", "哈喽", "嗨", "早上好", "早安", "下午好", "晚上好", "hello", "hi", "hey":
		return true
	}
	return false
}

func knowledgePolicyReply(answer string) <-chan AsyncChatResult {
	out := make(chan AsyncChatResult, 2)
	out <- AsyncChatResult{Answer: answer, Reference: map[string]interface{}{}}
	out <- AsyncChatResult{Answer: answer, Reference: map[string]interface{}{}, Final: true}
	close(out)
	return out
}
