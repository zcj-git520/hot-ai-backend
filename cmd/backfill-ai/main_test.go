package main

import (
	"testing"

	"hot-ai-backend/internal/models"
)

// 补跑要能识别出「哪些文章缺 AI 产出」。
func TestNeedsBackfill(t *testing.T) {
	cases := []struct {
		name string
		art  models.Article
		want bool
	}{
		{"全新文章没有审核产出", models.Article{}, true},
		{"有审核产出但没有职业影响", models.Article{
			AIDirectness: "direct", DepthLevel: "surface", AIConfidence: 0.9,
		}, true},
		{"审核产出与职业影响都齐了", models.Article{
			AIDirectness: "direct", DepthLevel: "surface", AIConfidence: 0.9,
			ProfessionImpacts: models.JSONPathList{
				map[string]interface{}{"profession": "交互设计师", "relevance": 0.9},
			},
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := needsBackfill(c.art); got != c.want {
				t.Errorf("needsBackfill = %v, 期望 %v", got, c.want)
			}
		})
	}
}

// 职业影响要能落成 models.JSONPathList
func TestToProfessionImpacts(t *testing.T) {
	impacts := []models.ProfessionImpact{
		{Profession: "交互设计师", Relevance: 0.92, Reason: "视觉工作被压缩"},
	}
	got := toProfessionImpacts(impacts)
	if len(got) != 1 {
		t.Fatalf("应有 1 条, 实际 %d", len(got))
	}
	// JSONPathList 的元素类型就是 map[string]interface{}，直接取用（无需类型断言）。
	m := got[0]
	if m["profession"] != "交互设计师" {
		t.Errorf("profession 不对: %#v", m["profession"])
	}
	if m["relevance"].(float64) != 0.92 {
		t.Errorf("relevance 不对: %#v", m["relevance"])
	}
}
