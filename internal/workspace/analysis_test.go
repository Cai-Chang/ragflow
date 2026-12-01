package workspace

import (
	"strings"
	"testing"
)

func TestSummarySegmentsPreserveEveryTableRowAndHeader(t *testing.T) {
	text := "<table><caption>规格</caption><tr><th>型号</th><th>功耗</th></tr>"
	for i := 0; i < 20; i++ {
		text += "<tr><td>" + strings.Repeat("甲", 30) + "</td><td>190W</td></tr>"
	}
	text += "</table>"
	parts, err := SplitAnalysisText(text, 300)
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, part := range parts {
		if !strings.Contains(part, "<th>型号</th>") || len([]rune(part)) > 300 {
			t.Fatal("header or budget lost")
		}
		rows += strings.Count(part, "190W")
	}
	if rows != 20 {
		t.Fatalf("rows lost: %d", rows)
	}
}
func TestReferenceRebasingDoesNotChangeDecimalValues(t *testing.T) {
	text, err := RebaseReferences("2.0GHz[1]，190W[2]", []int{8, 13})
	if err != nil || text != "2.0GHz[8]，190W[13]" {
		t.Fatalf("bad mapping %q %v", text, err)
	}
	if _, err := RebaseReferences("无效[3]", []int{1}); err == nil {
		t.Fatal("invented source accepted")
	}
	if len(ClaimUnits("2.0GHz[1]。190W[1]。")) != 2 {
		t.Fatal("decimal split into multiple claims")
	}
}

func TestSummaryKeepsParagraphsBetweenTables(t *testing.T) {
	table := "<table><tr><th>标题</th></tr><tr><td>" + strings.Repeat("数据", 150) + "</td></tr></table>"
	// Use rows small enough for the per-row budget.
	table = "<table><tr><th>标题</th></tr>" + strings.Repeat("<tr><td>数值190W</td></tr>", 20) + "</table>"
	parts, err := SplitAnalysisText("开头规定"+table+"中间说明"+table+"结尾例外", 300)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(parts, "")
	for _, word := range []string{"开头规定", "中间说明", "结尾例外"} {
		if !strings.Contains(joined, word) {
			t.Fatal("paragraph lost", word)
		}
	}
	if strings.Count(joined, "190W") != 40 {
		t.Fatal("table rows lost")
	}
}
