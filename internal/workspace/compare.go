package workspace

import "strings"

// TextChanges reports line multiplicity changes without asking a model to invent differences.
// A separate flag records ordering/whitespace changes when the line counts are unchanged.
type TextChanges struct {
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Reordered bool     `json:"reordered"`
}

func CompareTexts(before, after string) TextChanges {
	lines := func(text string) []string {
		result := []string{}
		for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				result = append(result, line)
			}
		}
		return result
	}
	a, b := lines(before), lines(after)
	ca, cb := map[string]int{}, map[string]int{}
	for _, line := range a {
		ca[line]++
	}
	for _, line := range b {
		cb[line]++
	}
	out := TextChanges{Added: []string{}, Removed: []string{}}
	for _, line := range a {
		if cb[line] > 0 {
			cb[line]--
		} else {
			out.Removed = append(out.Removed, line)
		}
	}
	for _, line := range b {
		if ca[line] > 0 {
			ca[line]--
		} else {
			out.Added = append(out.Added, line)
		}
	}
	out.Reordered = before != after && len(out.Added) == 0 && len(out.Removed) == 0
	return out
}
