package workspace

import (
	"math"
	"testing"
)

func TestRankingMetricsIncludeMissesAndExcludeUnlabelledCases(t *testing.T) {
	partial := ScoreRanking([]string{"a", "b"}, []string{"x", "a", "a"}, 3)
	if partial.Recall != .5 || partial.MRR != .5 || partial.Scored != 1 {
		t.Fatalf("incorrect partial score: %+v", partial)
	}
	ideal := 1 + 1/math.Log2(3)
	if math.Abs(partial.NDCG-(1/math.Log2(3))/ideal) > 1e-9 {
		t.Fatal("NDCG incorrect")
	}
	missed := ScoreRanking([]string{"b"}, []string{"a"}, 10)
	unlabelled := ScoreRanking(nil, []string{"a"}, 10)
	average := AverageMetrics([]RankingMetrics{partial, missed, unlabelled})
	if average.Cases != 3 || average.Scored != 2 || average.Recall != .25 || average.MRR != .25 {
		t.Fatalf("incorrect denominator: %+v", average)
	}
}
