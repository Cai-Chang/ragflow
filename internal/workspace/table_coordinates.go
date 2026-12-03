package workspace

import (
	"fmt"
	"golang.org/x/net/html"
	"regexp"
	"strconv"
	"strings"
)

var tableQueryNumbers = regexp.MustCompile(`[0-9]{3,}`)

// A question explicitly scoped to table values must not substitute a general
// prose statement for the rows identifying all requested models.
func TableScopedSources(query string, sources []Citation) []Citation {
	if !strings.Contains(query, "表内") && !strings.Contains(query, "表中") && !strings.Contains(query, "表里") {
		return sources
	}
	numbers := tableQueryNumbers.FindAllString(query, -1)
	if len(numbers) == 0 {
		return sources
	}
	matched := []Citation{}
	for _, source := range sources {
		if !strings.Contains(strings.ToLower(source.Content), "<table") {
			continue
		}
		all := true
		for _, number := range numbers {
			if !strings.Contains(source.Content, number) {
				all = false
				break
			}
		}
		if all {
			matched = append(matched, source)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return sources
}

// TableCoordinates presents original cells with their spans; it never invents
// a value for an empty or merged cell. Original HTML remains authoritative.
func TableCoordinates(text string) string {
	if !strings.Contains(strings.ToLower(text), "<table") || len(text) > 32000 {
		return ""
	}
	root, err := html.Parse(strings.NewReader(text))
	if err != nil {
		return ""
	}
	var out strings.Builder
	var cellText func(*html.Node) string
	cellText = func(n *html.Node) string {
		if n.Type == html.TextNode {
			return n.Data
		}
		var b strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			b.WriteString(cellText(c))
			if c.Data == "br" {
				b.WriteString(" ")
			}
		}
		return strings.TrimSpace(b.String())
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "table" {
			occupied := map[int]int{}
			row := 0
			var rows func(*html.Node)
			rows = func(r *html.Node) {
				if r != n && r.Data == "table" {
					return
				}
				if r.Type == html.ElementNode && r.Data == "tr" {
					row++
					col := 1
					for c := r.FirstChild; c != nil; c = c.NextSibling {
						if c.Type != html.ElementNode || (c.Data != "td" && c.Data != "th") {
							continue
						}
						for occupied[col] >= row {
							col++
						}
						rs, cs := 1, 1
						for _, a := range c.Attr {
							v, e := strconv.Atoi(a.Val)
							if e == nil && v > 0 && v <= 1000 {
								if a.Key == "rowspan" {
									rs = v
								}
								if a.Key == "colspan" {
									cs = v
								}
							}
						}
						fmt.Fprintf(&out, "行%d 列%d..%d 跨行至%d：%s\n", row, col, col+cs-1, row+rs-1, cellText(c))
						for k := col; k < col+cs; k++ {
							occupied[k] = row + rs - 1
						}
						col += cs
					}
					return
				}
				for c := r.FirstChild; c != nil; c = c.NextSibling {
					rows(c)
				}
			}
			rows(n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if out.Len() > 32000 {
		return ""
	}
	return out.String()
}
