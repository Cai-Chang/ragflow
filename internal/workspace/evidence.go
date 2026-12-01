package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var citationNumber = regexp.MustCompile(`\[(\d+)\]`)

func ParseGeneratedAnswer(text string, count int) (string, []int, bool, error) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	var result struct {
		Sufficient *bool  `json:"sufficient"`
		Answer     string `json:"answer"`
		Sources    []int  `json:"sources"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil || result.Sufficient == nil {
		return "", nil, false, errors.New("invalid answer JSON")
	}
	if !*result.Sufficient {
		return "", nil, false, nil
	}
	answer, ids, err := ValidateAnswer(result.Answer, result.Sources, count)
	return answer, ids, true, err
}

// PackEvidence retains whole chunks and allocates the budget across documents.
// The caller must disclose partial coverage; it must never imply a full-text review.
func PackEvidence(groups [][]Citation, budget int) ([]Citation, bool) {
	out := []Citation{}
	if len(groups) == 0 {
		return out, false
	}
	used := 0
	position := make([]int, len(groups))
	allocated := make([]int, len(groups))
	total := 0
	// Fairness is measured in characters, not chunk count: one giant spreadsheet
	// chunk must not consume the budget for a whole deployment manual.
	quota := budget / len(groups)
	for i, group := range groups {
		total += len(group)
		for position[i] < len(group) {
			cite := group[position[i]]
			cost := len([]rune(cite.Content))
			if allocated[i]+cost > quota {
				break
			}
			position[i]++
			allocated[i] += cost
			used += cost
			out = append(out, cite)
		}
	}
	// Redistribute unused shares, preferring the least-covered document.
	for {
		best := -1
		for i, group := range groups {
			if position[i] < len(group) && (best < 0 || allocated[i] < allocated[best]) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		cite := groups[best][position[best]]
		position[best]++
		cost := len([]rune(cite.Content))
		if used+cost > budget {
			continue
		}
		used += cost
		allocated[best] += cost
		out = append(out, cite)
	}
	return out, len(out) < total
}

// ValidateAnswer rejects invented citation numbers and aligns the answer's
// numbering with the compact source list returned to the workbench.
func ValidateAnswer(answer string, sources []int, count int) (string, []int, error) {
	if strings.TrimSpace(answer) == "" || len(sources) == 0 {
		return "", nil, errors.New("模型答案缺少可核验的证据来源")
	}
	used := map[int]bool{}
	for _, source := range sources {
		if source < 1 || source > count {
			return "", nil, errors.New("模型引用编号不正确")
		}
		used[source] = true
	}
	ids := make([]int, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	mapping := map[int]int{}
	for i, id := range ids {
		mapping[id] = i + 1
	}
	for _, match := range citationNumber.FindAllStringSubmatch(answer, -1) {
		id, _ := strconv.Atoi(match[1])
		if !used[id] {
			return "", nil, errors.New("答案包含未经声明的引用编号")
		}
	}
	hasReferences := citationNumber.MatchString(answer)
	answer = citationNumber.ReplaceAllStringFunc(answer, func(value string) string {
		id, _ := strconv.Atoi(value[1 : len(value)-1])
		return fmt.Sprintf("[%d]", mapping[id])
	})
	if !hasReferences {
		for i := range ids {
			answer += fmt.Sprintf(" [%d]", i+1)
		}
	}
	return answer, ids, nil
}
