package workspace

import (
	"context"
	"strings"
	"testing"
)

func TestExplicitTableLookupRouting(t *testing.T) {
	for _, q := range []string{"版本变更表中V2.7这一行的修改人是谁？", "类别表中第一行列出的第二个型号是什么？", "表格中registry-mirrors列第一个地址是什么？"} {
		r, e := DefaultIntentRouter().Route(context.Background(), IntentInput{Query: q, HasSelection: true})
		if e != nil || r.Decision.Intent != "question" || r.ContextMode != "independent" {
			t.Fatalf("%s: %+v %v", q, r, e)
		}
	}
	for _, q := range []string{"它在表里的第一个参数是什么？", "刚才那款在表中哪一行？"} {
		if !NeedsContext(q) {
			t.Fatal(q)
		}
	}
}
func TestTableCoordinatesPreservesMergedCells(t *testing.T) {
	got := TableCoordinates(`<table><tr><th rowspan="2">类别</th><th colspan="2">型号</th></tr><tr><td>A</td><td>B</td></tr><tr><td></td><td>C&amp;D</td><td>E</td></tr></table>`)
	for _, s := range []string{"行1 列1..1 跨行至2：类别", "行2 列2..2 跨行至2：A", "行3 列1..1 跨行至3：", "行3 列2..2 跨行至3：C&D"} {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %s: %s", s, got)
		}
	}
}

func TestTableScopedSourcesKeepsRequestedRows(t *testing.T) {
	s := []Citation{{Content: "所有产品一般支持8通道"}, {Content: "<table>A111:2 B222:2</table>"}, {Content: "<table>A111:8</table>"}}
	got := TableScopedSources("A111与B222表内数值是多少？", s)
	if len(got) != 1 || got[0].Content != s[1].Content {
		t.Fatal(got)
	}
	if len(TableScopedSources("A111与C333表内数值是多少？", s)) != len(s) {
		t.Fatal("missing table must retain retrieval evidence")
	}
	if len(TableScopedSources("请比较A111与B222", s)) != len(s) {
		t.Fatal("unscoped query must retain evidence")
	}
}
