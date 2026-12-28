package crawler

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// 成功信封：字段取自 AI 模块 /api/enrich 的统一契约
const enrichSuccessBody = `{
  "code": 200,
  "message": "success",
  "data": {
    "is_ai_related": true,
    "ai_directness": "direct",
    "ai_relevance_score": 0.93,
    "depth_level": "technical",
    "depth_score": 0.78,
    "category": "工具",
    "confidence": 0.91,
    "key_points": ["要点一", "要点二"],
    "summary": "这是一篇摘要",
    "keywords": ["大模型", "推理"],
    "reason": "文章讨论 AI 工具",
    "model": "glm-4",
    "related_tool_slugs": ["chatgpt", "claude"]
  }
}`

// fakeAIEnrich 模拟经 nginx 暴露的 AI 模块端点（/api/ai/enrich）。
//
// 其它路径一律 404，这样客户端如果还在打旧的 /api/ai-article，
// 测试会以 HTTP 错误的形式失败，而不会假通过。
type fakeAIEnrich struct {
	server *httptest.Server

	mu sync.Mutex

	// 端点响应行为
	status int
	body   string

	// 收到的请求
	calls    int
	path     string
	title    string
	content  string
	rawBody  string
	bodyKeys []string
}

func newFakeAIEnrich(t *testing.T) *fakeAIEnrich {
	t.Helper()

	f := &fakeAIEnrich{
		status: http.StatusOK,
		body:   enrichSuccessBody,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/ai/enrich", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		f.mu.Lock()
		f.calls++
		f.path = r.URL.Path
		f.rawBody = string(raw)
		var req map[string]interface{}
		if err := json.Unmarshal(raw, &req); err == nil {
			f.title, _ = req["title"].(string)
			f.content, _ = req["content"].(string)
			for k := range req {
				f.bodyKeys = append(f.bodyKeys, k)
			}
		}
		status, body := f.status, f.body
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"not found"}`))
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeAIEnrich) snapshot() (calls int, path, title, content string, bodyKeys []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.path, f.title, f.content, append([]string(nil), f.bodyKeys...)
}

func (f *fakeAIEnrich) lastRawBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rawBody
}

// assertFloat 浮点比较，容忍 JSON 解析带来的微小误差
func assertFloat(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, 期望 %v", name, got, want)
	}
}

// TestAnalyzeArticle 覆盖文章分析调用 AI 模块统一契约接口 /api/enrich。
//
// 生产背景：AI 模块把旧的裸 JSON 契约 /api/ai-article 升级成了带信封的
// /api/enrich，且业务错误的错误码在 body 的 code 字段里（HTTP 恒为 200）。
// 采集器如果只按 HTTP 状态码判错，会把 {"code":400,"data":null} 当成正常结果，
// 用一份空结果去覆盖文章的分类与摘要。
func TestAnalyzeArticle(t *testing.T) {
	ctx := context.Background()

	t.Run("成功时解析完整信封", func(t *testing.T) {
		f := newFakeAIEnrich(t)
		client := NewAIClient(f.server.URL)

		got, err := client.AnalyzeArticle(ctx, "某标题", "某正文内容", nil, nil)
		if err != nil {
			t.Fatalf("AnalyzeArticle 返回错误: %v", err)
		}
		if got == nil {
			t.Fatal("AnalyzeArticle 返回 nil 结果")
		}

		// 原有字段
		if got.Category != "工具" {
			t.Errorf("Category = %q, 期望 %q", got.Category, "工具")
		}
		if !got.IsAIRelated {
			t.Error("IsAIRelated = false, 期望 true")
		}
		if len(got.KeyPoints) != 2 || got.KeyPoints[0] != "要点一" || got.KeyPoints[1] != "要点二" {
			t.Errorf("KeyPoints = %v, 期望 [要点一 要点二]", got.KeyPoints)
		}
		if len(got.Keywords) != 2 || got.Keywords[0] != "大模型" || got.Keywords[1] != "推理" {
			t.Errorf("Keywords = %v, 期望 [大模型 推理]", got.Keywords)
		}
		assertFloat(t, "Confidence", got.Confidence, 0.91)
		if got.Summary != "这是一篇摘要" {
			t.Errorf("Summary = %q, 期望 %q", got.Summary, "这是一篇摘要")
		}
		if got.Reason != "文章讨论 AI 工具" {
			t.Errorf("Reason = %q, 期望 %q", got.Reason, "文章讨论 AI 工具")
		}
		if got.Model != "glm-4" {
			t.Errorf("Model = %q, 期望 %q", got.Model, "glm-4")
		}

		// 新增字段
		if got.AIDirectness != "direct" {
			t.Errorf("AIDirectness = %q, 期望 %q", got.AIDirectness, "direct")
		}
		assertFloat(t, "AIRelevanceScore", got.AIRelevanceScore, 0.93)
		if got.DepthLevel != "technical" {
			t.Errorf("DepthLevel = %q, 期望 %q", got.DepthLevel, "technical")
		}
		assertFloat(t, "DepthScore", got.DepthScore, 0.78)
		// T10：related_tool_slugs
		if len(got.RelatedToolSlugs) != 2 || got.RelatedToolSlugs[0] != "chatgpt" || got.RelatedToolSlugs[1] != "claude" {
			t.Errorf("RelatedToolSlugs = %v, 期望 [chatgpt claude]", got.RelatedToolSlugs)
		}

		// 请求侧：打的是新接口，且请求体是 {title, content}
		// （professions / tools 是可选字段，这里都没传，故不应出现在请求体里）
		calls, path, title, content, bodyKeys := f.snapshot()
		if calls != 1 {
			t.Errorf("/api/ai/enrich 调用次数 = %d, 期望 1", calls)
		}
		// 采集器经 nginx 访问 AI 模块，请求路径是 /api/ai/enrich
		// （nginx 规则 location /api/ai/ { proxy_pass http://ai_agent_backend/api/; }
		//  会把它映射成 AI 模块的 /api/enrich）
		if path != "/api/ai/enrich" {
			t.Errorf("请求路径 = %q, 期望 %q", path, "/api/ai/enrich")
		}
		if title != "某标题" {
			t.Errorf("请求 title = %q, 期望 %q", title, "某标题")
		}
		if content != "某正文内容" {
			t.Errorf("请求 content = %q, 期望 %q", content, "某正文内容")
		}
		for _, key := range bodyKeys {
			if key != "title" && key != "content" && key != "professions" && key != "tools" {
				t.Errorf("请求体含多余字段 %q, /api/ai/enrich 只接受 title、content 与可选的 professions / tools", key)
			}
		}
	})

	t.Run("传 tools 时候选清单进请求体，响应缺 related_tool_slugs 时为空", func(t *testing.T) {
		f := newFakeAIEnrich(t)
		// 模拟旧版/缺字段响应：没有 related_tool_slugs，其它字段照常
		f.body = `{"code":200,"message":"success","data":{
			"is_ai_related":true,"ai_directness":"direct","ai_relevance_score":0.8,
			"depth_level":"surface","depth_score":0.4,"category":"动态","confidence":0.8,
			"key_points":[],"summary":"摘要","keywords":[],"reason":"理由"
		}}`

		client := NewAIClient(f.server.URL)
		tools := []AIToolRef{
			{Slug: "chatgpt", Name: "ChatGPT", Aliases: []string{"GPT", "OpenAI"}},
			{Slug: "claude", Name: "Claude"},
		}
		got, err := client.AnalyzeArticle(ctx, "某标题", "某正文内容", nil, tools)
		if err != nil {
			t.Fatalf("AnalyzeArticle 返回错误: %v", err)
		}
		if len(got.RelatedToolSlugs) != 0 {
			t.Errorf("缺 related_tool_slugs 时应为空, 实际 %v", got.RelatedToolSlugs)
		}

		// 请求体里 tools 要与 agent 入参对齐：slug / name / aliases（空 aliases 省略）
		var raw struct {
			Tools []map[string]interface{} `json:"tools"`
		}
		if err := json.Unmarshal([]byte(f.lastRawBody()), &raw); err != nil {
			t.Fatalf("解析请求体失败: %v", err)
		}
		if len(raw.Tools) != 2 {
			t.Fatalf("请求体 tools 应有 2 项, 实际 %d: %s", len(raw.Tools), f.lastRawBody())
		}
		if raw.Tools[0]["slug"] != "chatgpt" || raw.Tools[0]["name"] != "ChatGPT" {
			t.Errorf("tools[0] 不对: %#v", raw.Tools[0])
		}
		if _, hasAliases := raw.Tools[1]["aliases"]; hasAliases {
			t.Errorf("空 aliases 应省略: %#v", raw.Tools[1])
		}
		aliases, _ := raw.Tools[0]["aliases"].([]interface{})
		if len(aliases) != 2 || aliases[0] != "GPT" || aliases[1] != "OpenAI" {
			t.Errorf("tools[0].aliases 不对: %#v", raw.Tools[0]["aliases"])
		}
	})

	t.Run("业务错误时返回错误并带出 message", func(t *testing.T) {
		f := newFakeAIEnrich(t)
		f.status = http.StatusOK
		f.body = `{"code":400,"message":"content 不能为空","data":null}`

		client := NewAIClient(f.server.URL)
		got, err := client.AnalyzeArticle(ctx, "某标题", "某正文内容", nil, nil)
		if err == nil {
			t.Fatalf("AnalyzeArticle 应返回错误, 实际得到结果 %+v", got)
		}
		if got != nil {
			t.Errorf("出错时结果应为 nil, 实际为 %+v", got)
		}
		if !strings.Contains(err.Error(), "content 不能为空") {
			t.Errorf("错误信息 %q 应包含业务错误的消息", err.Error())
		}
		if !strings.Contains(err.Error(), "400") {
			t.Errorf("错误信息 %q 应包含业务错误码 400", err.Error())
		}
		if !strings.Contains(err.Error(), "业务错误") {
			t.Errorf("错误信息 %q 应能看出是业务错误而不是 HTTP 错误", err.Error())
		}
	})

	t.Run("HTTP 错误时返回错误", func(t *testing.T) {
		f := newFakeAIEnrich(t)
		f.status = http.StatusInternalServerError
		f.body = `{"detail":"internal server error"}`

		client := NewAIClient(f.server.URL)
		got, err := client.AnalyzeArticle(ctx, "某标题", "某正文内容", nil, nil)
		if err == nil {
			t.Fatalf("AnalyzeArticle 应返回错误, 实际得到结果 %+v", got)
		}
		if got != nil {
			t.Errorf("出错时结果应为 nil, 实际为 %+v", got)
		}
		if !strings.Contains(err.Error(), "500") {
			t.Errorf("错误信息 %q 应包含 HTTP 状态码 500", err.Error())
		}
		if strings.Contains(err.Error(), "业务错误") {
			t.Errorf("错误信息 %q 是 HTTP 错误, 不应被归类为业务错误", err.Error())
		}
	})

	t.Run("业务成功但 data 为空时返回错误", func(t *testing.T) {
		f := newFakeAIEnrich(t)
		f.status = http.StatusOK
		f.body = `{"code":200,"message":"success","data":null}`

		client := NewAIClient(f.server.URL)
		got, err := client.AnalyzeArticle(ctx, "某标题", "某正文内容", nil, nil)
		if err == nil {
			t.Fatalf("AnalyzeArticle 应返回错误, 实际得到结果 %+v", got)
		}
		if got != nil {
			t.Errorf("出错时结果应为 nil, 实际为 %+v", got)
		}
		if !strings.Contains(err.Error(), "空数据") {
			t.Errorf("错误信息 %q 应说明返回的数据为空", err.Error())
		}
	})
}
