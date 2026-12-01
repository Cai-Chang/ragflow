package workspace

import (
	"regexp"
	"strings"
)

var productCode = regexp.MustCompile(`[0-9]{4,6}`)
var subjectPrefix = regexp.MustCompile(`[\p{Han}A-Za-z]+$`)

func productAttribute(query string) string {
	for _, entry := range []struct {
		words     []string
		attribute string
	}{
		{[]string{"最高加速频率", "加速频率"}, "最高加速频率"},
		{[]string{"基础频率", "基频"}, "基础频率"},
		{[]string{"内存通道"}, "内存通道数"},
		{[]string{"线程"}, "线程数"}, {[]string{"核心", "核数"}, "核心数"},
		{[]string{"功耗", "TDP", "tdp"}, "TDP功耗"}, {[]string{"缓存"}, "缓存容量"},
		{[]string{"参数", "特性", "规格"}, "参数特性"},
	} {
		for _, word := range entry.words {
			if strings.Contains(query, word) {
				return entry.attribute
			}
		}
	}
	return ""
}

// resolveProductFollowup uses the most recent authorized business turn only.
// It cannot take a value from an older attribute after a newer topic replaced it.
func resolveProductFollowup(query string, history []IntentTurn) (string, bool, bool) {
	if len(history) == 0 {
		return "", false, false
	}
	latest := history[len(history)-1]
	domain := latest.Query + " " + latest.Answer
	product := false
	for _, word := range []string{"处理器", "CPU", "cpu", "型号", "显卡", "服务器", "海光"} {
		if strings.Contains(domain, word) {
			product = true
			break
		}
	}
	if !product {
		return "", false, false
	}
	currentCodes := productCode.FindAllString(query, -1)
	singular := strings.Contains(query, "它") && !strings.Contains(query, "它们") || strings.Contains(query, "这款") || strings.Contains(query, "那款") || strings.Contains(query, "该型号") || strings.Contains(query, "这个型号")
	if singular && EnumerationQuery(latest.Query) && len(currentCodes) == 0 {
		return "", false, true
	}
	previousCodes := productCode.FindAllString(latest.Query, -1)
	unique := map[string]bool{}
	for _, code := range previousCodes {
		unique[code] = true
	}
	if singular && len(unique) != 1 {
		return "", false, true
	}
	if len(unique) != 1 || len(currentCodes) > 1 {
		return "", false, false
	}
	previous := ""
	for code := range unique {
		previous = code
	}
	target := previous
	if len(currentCodes) == 1 {
		target = currentCodes[0]
	} else if !singular {
		return "", false, false
	}
	attribute := productAttribute(query)
	if attribute == "" && len(currentCodes) == 1 {
		attribute = productAttribute(latest.Query)
	}
	if attribute == "" {
		return "", false, false
	}
	index := strings.Index(latest.Query, previous)
	prefix := ""
	if index >= 0 {
		prefix = subjectPrefix.FindString(latest.Query[:index])
	}
	for {
		old := prefix
		for _, word := range []string{"请问", "请", "帮我", "查询", "告诉我", "介绍", "一下", "关于", "分析"} {
			prefix = strings.TrimPrefix(prefix, word)
		}
		if old == prefix {
			break
		}
	}
	kind := "型号"
	for _, word := range []string{"处理器", "CPU", "cpu", "显卡", "服务器"} {
		if strings.Contains(domain, word) {
			kind = word
			break
		}
	}
	subject := prefix + target + kind
	if attribute == "参数特性" {
		return subject + "的参数特性有哪些？", true, false
	}
	return subject + "的" + attribute + "是多少？", true, false
}
