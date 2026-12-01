package workspace

import (
	"strings"
	"testing"
)

func TestPackEvidenceAllocatesAcrossDocumentsWithoutCuttingTables(t *testing.T) {
	groups := [][]Citation{{{Content: "AAAA"}, {Content: "BBBB"}}, {{Content: "CC"}}}
	got, partial := PackEvidence(groups, 6)
	if !partial || len(got) != 2 || !strings.Contains(got[0].Content+got[1].Content, "AAAA") || !strings.Contains(got[0].Content+got[1].Content, "CC") {
		t.Fatalf("unexpected budget packing: %v %v", got, partial)
	}
	got, partial = PackEvidence(groups, 10)
	if partial || len(got) != 3 {
		t.Fatalf("full coverage lost: %v %v", got, partial)
	}
}

func TestPackEvidenceDoesNotLetLargeTablesStarveOtherDocuments(t *testing.T) {
	groups := [][]Citation{{{Content: strings.Repeat("表", 80)}, {Content: strings.Repeat("格", 80)}}, {}}
	for i := 0; i < 20; i++ {
		groups[1] = append(groups[1], Citation{Content: strings.Repeat("文", 10)})
	}
	got, partial := PackEvidence(groups, 200)
	manual := 0
	for _, c := range got {
		if strings.HasPrefix(c.Content, "文") {
			manual += len([]rune(c.Content))
		}
	}
	if !partial || manual < 100 {
		t.Fatalf("manual starved by table: %d", manual)
	}
}

func TestGeneratedAnswerRejectsMalformedAndInventedSources(t *testing.T) {
	for _, text := range []string{`{"answer":"x"}`, `{"sufficient":true,"answer":"x [3]","sources":[3]}`, `not JSON`} {
		if _, _, _, err := ParseGeneratedAnswer(text, 2); err == nil {
			t.Fatalf("invalid answer accepted: %s", text)
		}
	}
	if answer, ids, sufficient, err := ParseGeneratedAnswer("```json\n{\"sufficient\":true,\"answer\":\"事实 [2]\",\"sources\":[2]}\n```", 2); err != nil || !sufficient || answer != "事实 [1]" || len(ids) != 1 {
		t.Fatalf("valid answer lost: %q %v", answer, err)
	}
}
