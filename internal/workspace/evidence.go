package workspace

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var citationNumber = regexp.MustCompile(`\[(\d+)\]`)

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
