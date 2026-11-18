package service

import (
	"context"
	"encoding/json"
	"testing"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
)

// agent 的 get_my_profile 工具一直在读 primary_profession 和 skill_keywords，
// 但这两个字段在模型里根本不存在 → 永远读不到，存进去也会被忽略。
func TestUserPreferencesRequestCarriesPrimaryProfession(t *testing.T) {
	raw := `{"primary_profession":"交互设计师","skill_keywords":["前端","AIGC工作流"]}`
	var req UserPreferencesRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if req.PrimaryProfession != "交互设计师" {
		t.Errorf("primary_profession 不对: %q", req.PrimaryProfession)
	}
	if len(req.SkillKeywords) != 2 {
		t.Errorf("skill_keywords 不对: %#v", req.SkillKeywords)
	}
}

func TestUserPreferencesModelRoundTripsPrimaryProfession(t *testing.T) {
	raw := `{"primary_profession":"交互设计师","skill_keywords":["前端"]}`
	var p models.UserPreferences
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if p.PrimaryProfession != "交互设计师" {
		t.Errorf("primary_profession 不对: %q", p.PrimaryProfession)
	}
	if len(p.SkillKeywords) != 1 {
		t.Errorf("skill_keywords 不对: %#v", p.SkillKeywords)
	}
}

// stubUserRepo 只实现 UpdateUserPreferences 用到的两个方法；
// 其余方法靠嵌入接口兜底，被误调用时会 panic（说明测试写错了）。
type stubUserRepo struct {
	repository.UserRepository
	stored *models.User
}

func (s *stubUserRepo) GetByID(ctx context.Context, id string) (*models.User, error) {
	return s.stored, nil
}

func (s *stubUserRepo) Update(ctx context.Context, user *models.User) error {
	s.stored = user
	return nil
}

// UpdateUserPreferences 是逐字段赋值：只加结构体字段不接线，值就静默丢了。
func TestUpdateUserPreferencesPersistsPrimaryProfession(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{ID: "u1"}}
	svc := NewUserService(repo, nil)

	req := &UserPreferencesRequest{
		PrimaryProfession: "交互设计师",
		SkillKeywords:     []string{"前端", "AIGC工作流"},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}
	if repo.stored.Preferences.PrimaryProfession != "交互设计师" {
		t.Errorf("primary_profession 没有写进 Preferences: %q", repo.stored.Preferences.PrimaryProfession)
	}
	if len(repo.stored.Preferences.SkillKeywords) != 2 {
		t.Errorf("skill_keywords 没有写进 Preferences: %#v", repo.stored.Preferences.SkillKeywords)
	}
}
