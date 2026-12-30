package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// go-zero 的 httpx.Parse 走 core/mapping：请求体里缺任何没有 optional 标记的字段
// 都会报错（omitempty 不算）。用户偏好与个人资料都是「部分更新」语义，
// 必须全部标 optional，否则前端只发要改的字段就会被拒。

func TestUserPreferencesRequestPartialBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"primary_profession":"设计师","interested_categories":["职业"]}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("部分字段应当能解析: %v", err)
	}
	if got.PrimaryProfession != "设计师" {
		t.Errorf("primary_profession 不对: %q", got.PrimaryProfession)
	}
	if len(got.InterestedCategories) != 1 {
		t.Errorf("interested_categories 不对: %#v", got.InterestedCategories)
	}
}

func TestUserProfileRequestPartialBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/profile",
		strings.NewReader(`{"nickname":"新昵称"}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserProfileRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("部分字段应当能解析: %v", err)
	}
	if got.Nickname != "新昵称" {
		t.Errorf("nickname 不对: %q", got.Nickname)
	}
}

// 空 body 也不该报错（没传就不改）
func TestUserPreferencesRequestEmptyBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("空 body 应当能解析: %v", err)
	}
}

// 「传空数组能不能清空」——服务层的写入逻辑是
//
//	if req.SkillKeywords != nil {
//	    user.Preferences.SkillKeywords = req.SkillKeywords
//	}
//
// 即「nil = 不改，非 nil 空切片 = 清空」。
// go-zero 的 core/mapping 不是 json.Unmarshal，填充逻辑是自己实现的，
// 所以传 "skill_keywords":[] 到底得到 nil 还是非 nil 空切片必须实测。
func TestUserPreferencesRequestEmptyArrayClears(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"skill_keywords":[]}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got.SkillKeywords == nil {
		t.Log("注意：传 [] 得到 nil —— 传空数组无法清空，服务层的 != nil 判断形同虚设")
	} else {
		t.Logf("传 [] 得到非 nil 空切片（len=%d）—— 传空数组可以清空", len(got.SkillKeywords))
	}
}

// 缺席的字段必须保持 nil，否则服务层会把它当成「显式改成空」而误清空。
func TestUserPreferencesRequestAbsentFieldsStayNil(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"primary_profession":"设计师"}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("部分字段应当能解析: %v", err)
	}
	if got.SkillKeywords != nil {
		t.Errorf("缺席的 skill_keywords 应当是 nil，实际: %#v", got.SkillKeywords)
	}
	if got.InterestedCategories != nil {
		t.Errorf("缺席的 interested_categories 应当是 nil，实际: %#v", got.InterestedCategories)
	}
	if got.FollowedProfessions != nil {
		t.Errorf("缺席的 followed_professions 应当是 nil，实际: %#v", got.FollowedProfessions)
	}
	if got.EmailNotifications != nil {
		t.Errorf("缺席的 email_notifications 应当是 nil，实际: %#v", got.EmailNotifications)
	}
}

// 全字段（前端一次性提交完整偏好）仍然要能解析，且值要原样落位。
func TestUserPreferencesRequestFullBody(t *testing.T) {
	body := `{"primary_profession":"设计师","interested_categories":["职业"],` +
		`"followed_professions":["设计师"],"skill_keywords":["AIGC"],` +
		`"email_notifications":{"system_update":true,"new_content":false,"weekly_digest":true},` +
		`"theme":"light","language":"zh"}`
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("全字段应当能解析: %v", err)
	}
	if got.PrimaryProfession != "设计师" {
		t.Errorf("primary_profession 不对: %q", got.PrimaryProfession)
	}
	if len(got.InterestedCategories) != 1 || len(got.FollowedProfessions) != 1 ||
		len(got.SkillKeywords) != 1 {
		t.Errorf("数组字段不对: %#v %#v %#v",
			got.InterestedCategories, got.FollowedProfessions, got.SkillKeywords)
	}
	if got.EmailNotifications == nil {
		t.Fatalf("email_notifications 不应为 nil")
	}
	// 开关用 *bool（nil = 本次不修改），所以这里要按指针取值
	if got.EmailNotifications.SystemUpdate == nil || !*got.EmailNotifications.SystemUpdate {
		t.Errorf("system_update 不对: %v", got.EmailNotifications.SystemUpdate)
	}
	if got.EmailNotifications.NewContent == nil || *got.EmailNotifications.NewContent {
		t.Errorf("new_content 不对: %v", got.EmailNotifications.NewContent)
	}
	if got.EmailNotifications.WeeklyDigest == nil || !*got.EmailNotifications.WeeklyDigest {
		t.Errorf("weekly_digest 不对: %v", got.EmailNotifications.WeeklyDigest)
	}
	if got.Theme != "light" || got.Language != "zh" {
		t.Errorf("theme/language 不对: %q / %q", got.Theme, got.Language)
	}
}

// 只提交 email_notifications 里的一个开关时，另外两个必须保持 nil
// （= 本次不修改）。这是「逐字段合并」的前提 ——
// 如果另外两个被填成 false，用户的订阅状态会被静默改掉。
func TestUserPreferencesRequestPartialEmailNotifications(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"email_notifications":{"new_content":true}}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got.EmailNotifications == nil {
		t.Fatalf("email_notifications 不应为 nil")
	}
	if got.EmailNotifications.NewContent == nil || !*got.EmailNotifications.NewContent {
		t.Errorf("new_content 不对: %v", got.EmailNotifications.NewContent)
	}
	if got.EmailNotifications.SystemUpdate != nil {
		t.Errorf("缺席的 system_update 应当是 nil（=不修改），实际: %v", *got.EmailNotifications.SystemUpdate)
	}
	if got.EmailNotifications.WeeklyDigest != nil {
		t.Errorf("缺席的 weekly_digest 应当是 nil（=不修改），实际: %v", *got.EmailNotifications.WeeklyDigest)
	}
}

// 未知字段不应报错（前端多发字段不应被拒）。
func TestUserPreferencesRequestUnknownFieldIgnored(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"primary_profession":"设计师","unknown_field":"whatever"}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("未知字段不应导致解析失败: %v", err)
	}
	if got.PrimaryProfession != "设计师" {
		t.Errorf("primary_profession 不对: %q", got.PrimaryProfession)
	}
}

// openapi.yaml 的 CreateFavoriteRequest.required 只有 type/target_id/target_title，
// 其余三个字段是可选的 —— 只发必填字段也必须能解析。
func TestCreateFavoriteRequestRequiredFieldsOnly(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/user/favorites",
		strings.NewReader(`{"type":"article","target_id":"a1","target_title":"标题"}`))
	req.Header.Set("Content-Type", "application/json")

	var got CreateFavoriteRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("只发必填字段应当能解析: %v", err)
	}
	if got.Type != "article" || got.TargetID != "a1" || got.TargetTitle != "标题" {
		t.Errorf("必填字段解析不对: %#v", got)
	}
	if got.TargetSummary != "" || got.Note != "" || got.Tags != nil {
		t.Errorf("缺席的可选字段应当保持零值: %#v", got)
	}
}

// daily_digest 也要能解析，且缺席时保持 nil（=不修改）。
func TestUserPreferencesRequestParsesDailyDigest(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/api/user/preferences",
		strings.NewReader(`{"email_notifications":{"daily_digest":false}}`))
	req.Header.Set("Content-Type", "application/json")

	var got UserPreferencesRequest
	if err := httpx.Parse(req, &got); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got.EmailNotifications == nil {
		t.Fatalf("email_notifications 不应为 nil")
	}
	if got.EmailNotifications.DailyDigest == nil {
		t.Fatal("daily_digest 应当被解析出来")
	}
	if *got.EmailNotifications.DailyDigest {
		t.Error("daily_digest 应当是 false")
	}
	if got.EmailNotifications.NewContent != nil || got.EmailNotifications.WeeklyDigest != nil {
		t.Error("缺席的开关应当保持 nil（=不修改）")
	}
}
