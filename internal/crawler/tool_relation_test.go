package crawler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"hot-ai-backend/internal/models"
)

// ---------------------------------------------------------------------------
// LoadOnlineToolsForEnrich / ToolCandidatesToAIToolRefs
// ---------------------------------------------------------------------------

// 只查在线工具（status=1 AND is_online=1 AND deleted_at IS NULL），并解析 aliases JSON。
func TestLoadOnlineToolsForEnrich(t *testing.T) {
	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT id, slug, name, aliases FROM `tools` WHERE status = ? AND is_online = ? AND deleted_at IS NULL ORDER BY id ASC")).
		WithArgs(1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "aliases"}).
			AddRow(1, "chatgpt", "ChatGPT", `["GPT","OpenAI"]`).
			AddRow(2, "claude", "Claude", nil).
			AddRow(3, "cursor", "Cursor", `not-json`).
			AddRow(4, "", "空 slug 应跳过", nil))

	tools, err := LoadOnlineToolsForEnrich(db)
	if err != nil {
		t.Fatalf("LoadOnlineToolsForEnrich 返回错误: %v", err)
	}
	if len(tools) != 3 {
		t.Fatalf("应返回 3 个候选（空 slug 跳过），实际 %d: %#v", len(tools), tools)
	}
	if tools[0].ID != 1 || tools[0].Slug != "chatgpt" || len(tools[0].Aliases) != 2 || tools[0].Aliases[0] != "GPT" {
		t.Errorf("tools[0] 不对: %#v", tools[0])
	}
	if tools[1].Slug != "claude" || len(tools[1].Aliases) != 0 {
		t.Errorf("aliases NULL 应为空: %#v", tools[1])
	}
	if tools[2].Slug != "cursor" || len(tools[2].Aliases) != 0 {
		t.Errorf("aliases 非法 JSON 应按无别名处理: %#v", tools[2])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

func TestToolCandidatesToAIToolRefs(t *testing.T) {
	if refs := ToolCandidatesToAIToolRefs(nil); len(refs) != 0 {
		t.Errorf("空候选应返回空: %#v", refs)
	}
	refs := ToolCandidatesToAIToolRefs([]ToolCandidate{
		{ID: 1, Slug: "chatgpt", Name: "ChatGPT", Aliases: []string{"GPT"}},
		{ID: 2, Slug: "", Name: "无 slug 跳过"},
		{ID: 3, Slug: "claude", Name: "Claude"},
	})
	if len(refs) != 2 {
		t.Fatalf("应返回 2 个 ref: %#v", refs)
	}
	if refs[0].Slug != "chatgpt" || refs[0].Name != "ChatGPT" || len(refs[0].Aliases) != 1 || refs[0].Aliases[0] != "GPT" {
		t.Errorf("refs[0] 不对: %#v", refs[0])
	}
	if refs[1].Slug != "claude" || len(refs[1].Aliases) != 0 {
		t.Errorf("refs[1] 不对: %#v", refs[1])
	}

	// 空 aliases 序列化时省略（与 agent 入参约定一致）
	raw, _ := json.Marshal(refs[1])
	if strings.Contains(string(raw), "aliases") {
		t.Errorf("空 aliases 不应出现在 JSON 里: %s", string(raw))
	}
}

// ---------------------------------------------------------------------------
// WriteAIArticleToolRelations
// ---------------------------------------------------------------------------

var testTools = []ToolCandidate{
	{ID: 1, Slug: "chatgpt", Name: "ChatGPT", Aliases: []string{"GPT"}},
	{ID: 2, Slug: "claude", Name: "Claude", Aliases: []string{"Anthropic"}},
	{ID: 3, Slug: "cursor", Name: "Cursor", Aliases: []string{"Cursor IDE"}},
}

const insertRelSQL = "INSERT IGNORE INTO `article_tool_relation` (`article_id`, `tool_id`, `source`, `score`) VALUES (?, ?, 'ai', ?)"

// 只写候选清单里存在的 slug（大小写不敏感）、去重、最多 3 条。
func TestWriteAIArticleToolRelationsMapsAndCaps(t *testing.T) {
	db, mock := newMockDB(t)

	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(3), 0.0).
		WillReturnResult(sqlmock.NewResult(3, 1))

	// unknown-tool 清单外 → 丢弃；ChatGPT/chatgpt 重复 → 只写一次；
	// 第 4 个存在的工具（如果有）超出 3 条上限 → 不写
	written, err := WriteAIArticleToolRelations(db, 101,
		[]string{"chatgpt", "unknown-tool", "ChatGPT", "CLAUDE", "cursor", "chatgpt"},
		testTools)
	if err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if written != 3 {
		t.Errorf("written = %d, 期望 3", written)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 最多 3 条：候选里第 4 个存在的 slug 不写。
func TestWriteAIArticleToolRelationsStopsAtThree(t *testing.T) {
	db, mock := newMockDB(t)
	tools := append([]ToolCandidate{}, testTools...)
	tools = append(tools, ToolCandidate{ID: 4, Slug: "midjourney", Name: "Midjourney"})

	for i := uint(1); i <= 3; i++ {
		mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
			WithArgs(uint(7), i, 0.0).
			WillReturnResult(sqlmock.NewResult(int64(i), 1))
	}

	written, err := WriteAIArticleToolRelations(db, 7,
		[]string{"chatgpt", "claude", "cursor", "midjourney"}, tools)
	if err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if written != 3 {
		t.Errorf("written = %d, 期望 3", written)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 幂等：重复跑时 INSERT IGNORE 命中已有行（含 manual 行）RowsAffected=0，不报错、不新增。
func TestWriteAIArticleToolRelationsIdempotent(t *testing.T) {
	db, mock := newMockDB(t)

	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(0, 0))

	written, err := WriteAIArticleToolRelations(db, 101, []string{"chatgpt", "claude"}, testTools)
	if err != nil {
		t.Fatalf("幂等重跑不应报错: %v", err)
	}
	if written != 0 {
		t.Errorf("已有行时 written = %d, 期望 0", written)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 单条写失败只记日志并继续写后面的 slug，返回 firstErr 供调用方记录。
func TestWriteAIArticleToolRelationsContinuesAfterFailure(t *testing.T) {
	db, mock := newMockDB(t)

	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(1), 0.0).
		WillReturnError(errors.New("boom"))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))

	written, err := WriteAIArticleToolRelations(db, 101, []string{"chatgpt", "claude"}, testTools)
	if err == nil {
		t.Fatal("第一条失败时应返回错误")
	}
	if written != 1 {
		t.Errorf("written = %d, 期望 1（第二条成功）", written)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 只有清单外的 slug / 空输入 / 空 articleID → 一条 SQL 都不发。
func TestWriteAIArticleToolRelationsNoop(t *testing.T) {
	db, mock := newMockDB(t)

	written, err := WriteAIArticleToolRelations(db, 101, []string{"unknown", " "}, testTools)
	if err != nil || written != 0 {
		t.Errorf("清单外 slug 应全部丢弃: written=%d err=%v", written, err)
	}
	written, err = WriteAIArticleToolRelations(db, 0, []string{"chatgpt"}, testTools)
	if err != nil || written != 0 {
		t.Errorf("articleID=0 应 no-op: written=%d err=%v", written, err)
	}
	written, err = WriteAIArticleToolRelations(db, 101, nil, testTools)
	if err != nil || written != 0 {
		t.Errorf("空 slug 列表应 no-op: written=%d err=%v", written, err)
	}
	written, err = WriteAIArticleToolRelations(db, 101, []string{"chatgpt"}, nil)
	if err != nil || written != 0 {
		t.Errorf("空候选应 no-op: written=%d err=%v", written, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("不应有任何 SQL: %v", err)
	}
}

// ---------------------------------------------------------------------------
// MatchToolSlugs（存量兜底匹配规则；cmd/backfill-ai 也复用）
// ---------------------------------------------------------------------------

func TestMatchToolSlugs(t *testing.T) {
	tools := []ToolCandidate{
		{ID: 1, Slug: "chatgpt", Name: "ChatGPT", Aliases: []string{"GPT", "OpenAI"}},
		{ID: 2, Slug: "claude", Name: "Claude", Aliases: []string{"Anthropic"}},
		{ID: 3, Slug: "midjourney", Name: "Midjourney", Aliases: []string{"MJ"}},
		{ID: 4, Slug: "cursor", Name: "Cursor", Aliases: []string{"Cursor IDE"}},
		{ID: 5, Slug: "copilot", Name: "GitHub Copilot", Aliases: []string{"Copilot", "GH Copilot"}},
	}

	cases := []struct {
		name    string
		title   string
		summary string
		want    []string
	}{
		{"标题命中工具名（大小写不敏感）", "chatgpt 发布新版本", "", []string{"chatgpt"}},
		{"标题命中别名（MJ）", "用 MJ 做海报", "", []string{"midjourney"}},
		{"摘要命中 slug 附近但不是包含（不中）", "一篇普通文章", "用 CURZOR 写代码", nil},
		{"摘要命中 slug（大小写不敏感包含）", "一篇普通文章", "用 CURSOR 写代码", []string{"cursor"}},
		{"标题和摘要都命中同一工具只出一条", "ChatGPT 更新", "GPT 更好用了", []string{"chatgpt"}},
		{"都未命中", "今天天气不错", "适合出门散步", nil},
		{"空标题空摘要不命中", "", "", nil},
		{"标题多工具命中按候选顺序", "Claude 与 ChatGPT 对比", "", []string{"chatgpt", "claude"}},
		{"超过 3 个只取 3 个", "ChatGPT Claude Midjourney Cursor Copilot 横评", "",
			[]string{"chatgpt", "claude", "midjourney"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MatchToolSlugs(c.title, c.summary, tools)
			if len(got) != len(c.want) {
				t.Fatalf("MatchToolSlugs = %v, 期望 %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("MatchToolSlugs = %v, 期望 %v", got, c.want)
					break
				}
			}
		})
	}
}

// 标题命中优先于仅摘要命中：摘要先命中的工具不能挤掉标题命中的工具。
func TestMatchToolSlugsTitleBeforeSummary(t *testing.T) {
	tools := []ToolCandidate{
		{ID: 1, Slug: "chatgpt", Name: "ChatGPT"},
		{ID: 2, Slug: "claude", Name: "Claude"},
		{ID: 3, Slug: "cursor", Name: "Cursor"},
		{ID: 4, Slug: "midjourney", Name: "Midjourney"},
	}
	// 标题只命中 midjourney（候选里排最后），摘要命中前三个 → 标题命中仍排第一
	got := MatchToolSlugs("Midjourney 实战", "结合 ChatGPT、Claude、Cursor 使用效果更好", tools)
	want := []string{"midjourney", "chatgpt", "claude"}
	if len(got) != len(want) {
		t.Fatalf("MatchToolSlugs = %v, 期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("MatchToolSlugs = %v, 期望 %v", got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// ProcessAndStoreArticle 集成：enrich 传 tools、响应写 article_tool_relation
// ---------------------------------------------------------------------------

// fakeEnrichTranslator 同时假扮 /api/ai/enrich 与 /api/ai/translate。
type fakeEnrichTranslator struct {
	server *httptest.Server
	// 收到的 enrich 请求体
	enrichBody map[string]interface{}
}

func newFakeEnrichTranslator(t *testing.T, enrichBody string) *fakeEnrichTranslator {
	t.Helper()
	f := &fakeEnrichTranslator{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ai/enrich", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&f.enrichBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(enrichBody))
	})
	mux.HandleFunc("/api/ai/translate", func(w http.ResponseWriter, r *http.Request) {
		var req TranslateRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		text := req.Content
		if !containsChinese(req.Content) {
			text = "译文:" + req.Content
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TranslateResponse{Success: true, TranslatedText: text})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

const enrichBodyWithToolSlugs = `{"code":200,"message":"success","data":{
  "is_ai_related":true,"ai_directness":"direct","ai_relevance_score":0.9,
  "depth_level":"technical","depth_score":0.7,"category":"工具","confidence":0.9,
  "key_points":["要点一"],"summary":"这是一段中文摘要","keywords":[],"reason":"讨论 AI 工具",
  "profession_impacts":[{"profession":"交互设计师","relevance":0.8}],
  "related_tool_slugs":["chatgpt","no-such-tool","claude","cursor"]
}}`

// expectArticlePublishSQL 按 ProcessAndStoreArticle 的执行顺序补齐到「文章入库 + 统计」
// 为止的 SQL 期望；返回后由测试自行追加 article_tool_relation 的期望。
func expectArticlePublishSQL(t *testing.T, mock sqlmock.Sqlmock, url string) {
	t.Helper()

	// 2. 幂等检查：未入库
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))
	// 3.5 语义去重：指纹未命中
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `articles` WHERE content_fingerprint = ?")).
		WithArgs(sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))
	// 4. 职业清单 + 在线工具候选
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `name` FROM `professions`")).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("交互设计师"))
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT id, slug, name, aliases FROM `tools` WHERE status = ? AND is_online = ? AND deleted_at IS NULL ORDER BY id ASC")).
		WithArgs(1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "aliases"}).
			AddRow(1, "chatgpt", "ChatGPT", `["GPT"]`).
			AddRow(2, "claude", "Claude", nil).
			AddRow(3, "cursor", "Cursor", nil))
	// 8. 来源：不存在 → 新建
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `sources` WHERE domain = ?")).
		WithArgs("example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `sources`")).
		WillReturnResult(sqlmock.NewResult(7, 1))
	// 10. 文章入库 + 发布事件 outbox（同一个事务）
	//
	// 文章行与 article_publish_events 行必须一起提交 ——
	// 要么都成功，要么都回滚，发信失败绝不影响文章入库。
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `articles`")).
		WillReturnResult(sqlmock.NewResult(101, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `article_publish_events`")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	// 11. 文章统计
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `article_stats`")).
		WillReturnResult(sqlmock.NewResult(1, 1))
}

// enrich 返回的 related_tool_slugs → 按在线工具映射写 article_tool_relation(source='ai')：
// 清单外的 no-such-tool 丢弃、最多 3 条（第 4 个 cursor 不写）。
func TestProcessAndStoreArticleWritesToolRelations(t *testing.T) {
	const url = "https://example.com/ai-tools-article"
	db, mock := newMockDB(t)

	expectArticlePublishSQL(t, mock, url)
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))

	ai := newFakeEnrichTranslator(t, enrichBodyWithToolSlugs)

	article := models.Article{
		Title:       "ChatGPT 与 Claude 对比",
		Content:     "这是一段中文正文内容，用于测试采集入库与工具关联写入。",
		OriginalURL: url,
		SourceName:  "Example",
	}
	if err := ProcessAndStoreArticle(context.Background(), article, db, true, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	// enrich 请求要带上在线工具候选（slug/name/aliases）
	rawTools, ok := ai.enrichBody["tools"].([]interface{})
	if !ok || len(rawTools) != 3 {
		t.Fatalf("enrich 请求应带 3 个候选工具, 实际: %#v", ai.enrichBody["tools"])
	}
	first, _ := rawTools[0].(map[string]interface{})
	if first["slug"] != "chatgpt" || first["name"] != "ChatGPT" {
		t.Errorf("tools[0] 不对: %#v", first)
	}
	if profs, ok := ai.enrichBody["professions"].([]interface{}); !ok || len(profs) != 1 || profs[0] != "交互设计师" {
		t.Errorf("professions 也应照常传: %#v", ai.enrichBody["professions"])
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望（文章入库 + 关联写入）: %v", err)
	}
}

// 写关联失败只记日志：文章照常入库、ProcessAndStoreArticle 仍返回 nil。
func TestProcessAndStoreArticleToolRelationFailureDoesNotBlockPublish(t *testing.T) {
	const url = "https://example.com/ai-tools-article-fail"
	db, mock := newMockDB(t)

	expectArticlePublishSQL(t, mock, url)
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(1), 0.0).
		WillReturnError(errors.New("relation table is on fire"))
	mock.ExpectExec(regexp.QuoteMeta(insertRelSQL)).
		WithArgs(uint(101), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))

	ai := newFakeEnrichTranslator(t, enrichBodyWithToolSlugs)

	article := models.Article{
		Title:       "ChatGPT 与 Claude 对比",
		Content:     "这是一段中文正文内容，用于测试采集入库与工具关联写入失败时的隔离。",
		OriginalURL: url,
		SourceName:  "Example",
	}
	if err := ProcessAndStoreArticle(context.Background(), article, db, true, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("写关联失败不应让文章入库报错返回: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("文章入库/统计期望未满足（写关联失败影响了主流程）: %v", err)
	}
}
