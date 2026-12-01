package workspace

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var tableRows = regexp.MustCompile(`(?is)<tr\b[^>]*>.*?</tr>`)
var tableCaption = regexp.MustCompile(`(?is)<caption\b[^>]*>.*?</caption>`)
var tableBlocks = regexp.MustCompile(`(?is)<table\b[^>]*>.*?</table>`)

// SplitAnalysisText preserves table rows and repeats the original column headers.
// Every segment keeps the same original citation ID; no new source is invented.
func SplitAnalysisText(text string, limit int) ([]string, error) {
	if limit < 100 {
		return nil, errors.New("analysis segment budget too small")
	}
	if len([]rune(text)) <= limit {
		return []string{text}, nil
	}
	blocks := tableBlocks.FindAllStringIndex(text, -1)
	if len(blocks) > 0 && !(len(blocks) == 1 && blocks[0][0] == 0 && blocks[0][1] == len(text)) {
		out := []string{}
		start := 0
		for _, block := range blocks {
			if block[0] > start {
				parts, err := SplitAnalysisText(text[start:block[0]], limit)
				if err != nil {
					return nil, err
				}
				out = append(out, parts...)
			}
			parts, err := SplitAnalysisText(text[block[0]:block[1]], limit)
			if err != nil {
				return nil, err
			}
			out = append(out, parts...)
			start = block[1]
		}
		if start < len(text) {
			parts, err := SplitAnalysisText(text[start:], limit)
			if err != nil {
				return nil, err
			}
			out = append(out, parts...)
		}
		return out, nil
	}
	if strings.Contains(strings.ToLower(text), "<table") {
		rows := tableRows.FindAllString(text, -1)
		if len(rows) > 0 {
			header := tableCaption.FindString(text)
			body := []string{}
			for _, row := range rows {
				if strings.Contains(strings.ToLower(row), "<th") {
					header += row
				} else {
					body = append(body, row)
				}
			}
			prefix := "<table>" + header
			if len([]rune(prefix))+20 >= limit {
				return nil, errors.New("表头超过分析批次上限，请调整批次大小")
			}
			out := []string{}
			current := prefix
			for _, row := range body {
				if len([]rune(prefix+row+"</table>")) > limit {
					return nil, errors.New("单个表格行超过批次上限，请提高批次大小或拆分原文表格")
				}
				if len([]rune(current+row+"</table>")) > limit {
					out = append(out, current+"</table>")
					current = prefix
				}
				current += row
			}
			if current != prefix {
				out = append(out, current+"</table>")
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	runes := []rune(text)
	out := []string{}
	for len(runes) > 0 {
		end := limit
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[:end]))
		runes = runes[end:]
	}
	return out, nil
}

func RebaseReferences(text string, indices []int) (string, error) {
	valid := true
	out := citationNumber.ReplaceAllStringFunc(text, func(value string) string {
		n, _ := strconv.Atoi(value[1 : len(value)-1])
		if n < 1 || n > len(indices) {
			valid = false
			return value
		}
		return "[" + strconv.Itoa(indices[n-1]) + "]"
	})
	if !valid {
		return "", errors.New("摘要引用映射无效")
	}
	return out, nil
}

// ClaimUnits is deterministic: the verifier must return one verdict per supplied
// unit, rather than choosing which statements it wants to verify.
func ClaimUnits(answer string) []string {
	split := regexp.MustCompile(`[。；！？\n]+`)
	out := []string{}
	for _, value := range split.Split(answer, -1) {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}
