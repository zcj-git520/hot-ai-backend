package models

import (
	"encoding/json"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func TestArticleJSONFieldsMapToColumns(t *testing.T) {
	s, err := schema.Parse(&Article{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("解析模型失败: %v", err)
	}
	for _, want := range []string{
		"key_points", "ai_reason", "keywords", "profession_impacts",
	} {
		if _, ok := s.FieldsByDBName[want]; !ok {
			t.Errorf("模型缺少字段 %s", want)
		}
	}
}

func TestJSONStringListRoundTrip(t *testing.T) {
	var l JSONStringList
	if err := json.Unmarshal([]byte(`["甲","乙"]`), &l); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if len(l) != 2 || l[0] != "甲" {
		t.Fatalf("内容不对: %#v", l)
	}
}

func TestJSONPathListHoldsProfessionImpacts(t *testing.T) {
	var l JSONPathList
	raw := `[{"profession":"交互设计师","relevance":0.92}]`
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if len(l) != 1 {
		t.Fatalf("应有 1 条, 实际 %d", len(l))
	}
	m := l[0]
	if m["profession"] != "交互设计师" {
		t.Errorf("profession 不对: %#v", m["profession"])
	}
}
