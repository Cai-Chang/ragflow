package workspace

import "math"

type RankingMetrics struct {
	Recall  float64 `json:"recall"`
	MRR     float64 `json:"mrr"`
	NDCG    float64 `json:"ndcg"`
	HitRate float64 `json:"hit_rate"`
	Scored  int     `json:"scored"`
	Cases   int     `json:"cases"`
	Errors  int     `json:"errors"`
}

func ScoreRanking(expected, ranked []string, k int) RankingMetrics {
	result := RankingMetrics{Cases: 1}
	gold := map[string]bool{}
	for _, id := range expected {
		gold[id] = true
	}
	if len(gold) == 0 || k < 1 {
		return result
	}
	result.Scored = 1
	if len(ranked) > k {
		ranked = ranked[:k]
	}
	seen := map[string]bool{}
	hits := 0
	dcg := 0.0
	for i, id := range ranked {
		if gold[id] && !seen[id] {
			hits++
			seen[id] = true
			dcg += 1 / math.Log2(float64(i+2))
			if result.MRR == 0 {
				result.MRR = 1 / float64(i+1)
			}
		}
	}
	result.Recall = float64(hits) / float64(len(gold))
	if hits > 0 {
		result.HitRate = 1
	}
	ideal := 0.0
	for i := 0; i < len(gold) && i < k; i++ {
		ideal += 1 / math.Log2(float64(i+2))
	}
	result.NDCG = dcg / ideal
	return result
}
func AverageMetrics(rows []RankingMetrics) RankingMetrics {
	var total RankingMetrics
	for _, r := range rows {
		total.Cases += r.Cases
		total.Errors += r.Errors
		total.Scored += r.Scored
		if r.Scored > 0 {
			total.Recall += r.Recall
			total.MRR += r.MRR
			total.NDCG += r.NDCG
			total.HitRate += r.HitRate
		}
	}
	if total.Scored > 0 {
		n := float64(total.Scored)
		total.Recall /= n
		total.MRR /= n
		total.NDCG /= n
		total.HitRate /= n
	}
	return total
}
