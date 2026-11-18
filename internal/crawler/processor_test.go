package crawler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"hot-ai-backend/internal/models"
)

func TestContentFingerprintIgnoresWhitespaceAndTags(t *testing.T) {
	a := contentFingerprint("<p>你好   世界</p>\n<div>再见</div>")
	b := contentFingerprint("你好世界再见")
	if a == "" {
		t.Fatal("指纹不应为空")
	}
	if a != b {
		t.Fatalf("去空白/标签后指纹应相同: %q vs %q", a, b)
	}
}

func TestContentFingerprintDiffersForDifferentContent(t *testing.T) {
	if contentFingerprint("文章甲") == contentFingerprint("文章乙") {
		t.Fatal("不同内容指纹不应相同")
	}
}

func TestContainsChinese(t *testing.T) {
	if !containsChinese("这是一段中文内容") {
		t.Error("中文应被识别")
	}
	if containsChinese("this is entirely english text") {
		t.Error("纯英文不应被识别为中文")
	}
}

func TestTranslationStatusOf(t *testing.T) {
	cases := []struct {
		name                          string
		titleOK, summaryOK, contentOK bool
		contentChinese               bool
		want                          string
	}{
		{"全部成功", true, true, true, false, TranslationStatusOK},
		{"正文失败", true, true, false, false, TranslationStatusPartial},
		{"摘要失败", true, false, true, false, TranslationStatusPartial},
		{"标题失败", false, true, true, false, TranslationStatusFailed},
		{"原文即中文", true, true, true, true, TranslationStatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := translationStatus(c.titleOK, c.summaryOK, c.contentOK, c.contentChinese)
			if got != c.want {
				t.Errorf("translationStatus = %q, 期望 %q", got, c.want)
			}
		})
	}
}

func TestNeedsRetranslation(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{TranslationStatusOK, false},
		{TranslationStatusUnknown, true},
		{TranslationStatusPartial, true},
		{TranslationStatusFailed, true},
		{"", true}, // 老数据没有状态，一律当作需要补译
	}
	for _, c := range cases {
		if got := needsRetranslation(c.status); got != c.want {
			t.Errorf("needsRetranslation(%q) = %v, 期望 %v", c.status, got, c.want)
		}
	}
}

// fakeAI 是假的 AI 翻译服务，用来在测试里驱动采集器的翻译调用。
type fakeAI struct {
	server *httptest.Server
	calls  atomic.Int32
}

// newFakeAI 起一个假的 AI 翻译服务。
//
// 行为对齐真实 AI 模块（hot-ai-agent/src/chains/translate_chain.py）：
// 中文原样返回（不翻），非中文返回加前缀的译文。
// failEnglish 为 true 时，非中文的翻译请求直接返回 500，模拟翻译失败（限速/超时）。
func newFakeAI(t *testing.T, failEnglish bool) *fakeAI {
	t.Helper()

	f := &fakeAI{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path != "/api/ai/translate" {
			http.NotFound(w, r)
			return
		}
		var req TranslateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if failEnglish && !containsChinese(req.Content) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		text := req.Content
		if !containsChinese(req.Content) {
			text = "译文:" + req.Content
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TranslateResponse{Success: true, TranslatedText: text})
	}))
	t.Cleanup(f.server.Close)
	return f
}

// TestProcessAndStoreArticleRetranslatesIncomplete 译文不完整的已入库文章必须走补译分支。
//
// 幂等检查在翻译之前，命中就 return nil —— 当初入库时正文翻译失败的文章，
// 之后每轮采集都被挡住，永远没有补译机会（线上有 27 篇正文仍是纯英文）。
func TestProcessAndStoreArticleRetranslatesIncomplete(t *testing.T) {
	const url = "https://example.com/half-translated"

	for _, status := range []string{TranslationStatusPartial, TranslationStatusFailed, TranslationStatusUnknown, ""} {
		t.Run("状态="+status, func(t *testing.T) {
			db, mock := newMockDB(t)

			// 1. 幂等检查：已入库
			mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
				WithArgs(url).
				WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

			// 2. 读译文状态：不是 ok → 需要补译
			mock.ExpectQuery(regexp.QuoteMeta("SELECT `translation_status` FROM `articles` WHERE original_url = ?")).
				WithArgs(url).
				WillReturnRows(sqlmock.NewRows([]string{"translation_status"}).AddRow(status))

			// 3. 取已入库的原文（标题/摘要已是中文，正文还是英文）
			mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `articles` WHERE original_url = ?")).
				WithArgs(url).
				WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content", "original_url", "translation_status"}).
					AddRow(11, "中文标题", "中文摘要", "this is the english body", url, status))

			// 4. 回写译文：只更新译文相关字段
			//    GORM 对 map 更新按 key 排序，SET 顺序是 content/summary/title/translation_status/updated_at
			mock.ExpectExec(regexp.QuoteMeta("UPDATE `articles` SET")).
				WithArgs("译文:this is the english body", "中文摘要", "中文标题", TranslationStatusOK, sqlmock.AnyArg(), 11).
				WillReturnResult(sqlmock.NewResult(0, 1))

			ai := newFakeAI(t, false)

			article := models.Article{
				Title:       "Some English Title",
				Content:     "this is the english body",
				Summary:     "english summary",
				OriginalURL: url,
				SourceName:  "Example",
			}

			if err := ProcessAndStoreArticle(context.Background(), article, db, true, NewAIClient(ai.server.URL)); err != nil {
				t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
			}

			// UPDATE 没被执行说明没走补译分支，这里会失败（不会被吞掉）
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("译文不完整的文章应被补译；未满足的 SQL 期望: %v", err)
			}

			if got := ai.calls.Load(); got != 3 {
				t.Errorf("补译应调用 3 次翻译（标题/摘要/正文），实际 %d 次", got)
			}
		})
	}
}

// TestProcessAndStoreArticleSkipsCompleteTranslation 译文完整的文章直接跳过，
// 不能有多余的模型调用与写库。
func TestProcessAndStoreArticleSkipsCompleteTranslation(t *testing.T) {
	const url = "https://example.com/well-translated"

	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

	mock.ExpectQuery(regexp.QuoteMeta("SELECT `translation_status` FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"translation_status"}).AddRow(TranslationStatusOK))

	ai := newFakeAI(t, false)

	article := models.Article{
		Title:       "中文标题",
		Content:     "这是中文正文",
		Summary:     "中文摘要",
		OriginalURL: url,
		SourceName:  "Example",
	}

	if err := ProcessAndStoreArticle(context.Background(), article, db, true, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("译文完整的文章应直接跳过；未满足的 SQL 期望: %v", err)
	}

	if got := ai.calls.Load(); got != 0 {
		t.Errorf("译文完整的文章不该再调模型，实际调了 %d 次", got)
	}
}

// TestRetranslateKeepsOriginalWhenTranslateFails 补译失败时不能把已译好的字段写成空值，
// 译文状态也不能谎报 ok —— 状态不对，下一轮才会继续补译。
func TestRetranslateKeepsOriginalWhenTranslateFails(t *testing.T) {
	const url = "https://example.com/translate-fails"

	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content", "original_url", "translation_status"}).
			AddRow(12, "中文标题", "中文摘要", "this is the english body", url, TranslationStatusPartial))

	// 补译失败：正文没译出来 → 只回写译文状态，标题/摘要/正文保持原样
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `articles` SET")).
		WithArgs("中文摘要", "中文标题", TranslationStatusPartial, sqlmock.AnyArg(), 12).
		WillReturnResult(sqlmock.NewResult(0, 1))

	ai := newFakeAI(t, true) // 非中文的翻译请求返回 500

	existing := models.Article{OriginalURL: url}
	if err := retranslateArticle(context.Background(), existing, db, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("retranslateArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("补译失败时应只回写译文状态；未满足的 SQL 期望: %v", err)
	}
}
