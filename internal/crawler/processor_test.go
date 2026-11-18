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
		{"全部成功且正文已是中文", true, true, true, true, TranslationStatusOK},
		{"原文即中文", true, true, true, true, TranslationStatusOK},
		{"正文翻译失败可重试", true, true, false, false, TranslationStatusPartial},
		{"调用成功但正文仍非中文", true, true, true, false, TranslationStatusBlocked},
		{"标题失败", false, true, true, false, TranslationStatusFailed},
		// 摘要没译好不影响状态判定 —— 状态只描述"正文能不能读"
		{"摘要失败但正文已是中文", true, false, true, true, TranslationStatusOK},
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
		// 供应商拒答：重译也是同样的结果，不再重试
		{TranslationStatusBlocked, false},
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

// newEchoingAI 起一个"原样回显"的假翻译服务。
//
// 模拟供应商的内容安全拒答：调用成功，但返回的还是原文（英文）——
// 这种"成功"不是译文（线上 400/回显导致 8 篇文章被误标成 ok）。
func newEchoingAI(t *testing.T) *fakeAI {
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
		// 原样回显：中文输入原样返回，非中文输入也原样返回（= 没译）
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TranslateResponse{Success: true, TranslatedText: req.Content})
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

// TestRetranslateMarksBlockedWhenVendorEchoesEnglish 供应商原样回显英文时
// （调用成功但正文根本没译），状态必须是 blocked，不能是 ok ——
// 状态骗人，前台就会把没译的正文显示成"已译"。
//
// 正文也不能被回显内容覆盖：保留英文原文，只用状态标记"译文不可用"。
func TestRetranslateMarksBlockedWhenVendorEchoesEnglish(t *testing.T) {
	const url = "https://example.com/vendor-echo"

	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content", "original_url", "translation_status"}).
			AddRow(13, "English Title", "english summary", "this is the english body", url, TranslationStatusUnknown))

	// 正文没被回显内容覆盖：只回写 title / summary / translation_status
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `articles` SET")).
		WithArgs("english summary", "English Title", TranslationStatusBlocked, sqlmock.AnyArg(), 13).
		WillReturnResult(sqlmock.NewResult(0, 1))

	ai := newEchoingAI(t)

	existing := models.Article{OriginalURL: url}
	if err := retranslateArticle(context.Background(), existing, db, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("retranslateArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("供应商拒答时应标成 blocked 且保留英文原文；未满足的 SQL 期望: %v", err)
	}
}

// TestRetranslateMarksChineseOriginalAsOK 正文本来就是中文的文章不用再翻，
// 但状态要落成 ok —— 否则中文源的文章（量子位、雷峰网等）永远停在迁移 024
// 回填的 unknown，前台按状态显示「已译 / 未译」时会显示成"状态未知"。
func TestRetranslateMarksChineseOriginalAsOK(t *testing.T) {
	const url = "https://example.com/chinese-original"

	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content", "original_url", "translation_status"}).
			AddRow(14, "中文标题", "中文摘要", "这是一段中文正文", url, TranslationStatusUnknown))

	// 只写译文状态，不碰标题/摘要/正文
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `articles` SET `translation_status`")).
		WithArgs(TranslationStatusOK, sqlmock.AnyArg(), 14).
		WillReturnResult(sqlmock.NewResult(0, 1))

	ai := newFakeAI(t, false)

	existing := models.Article{OriginalURL: url}
	if err := retranslateArticle(context.Background(), existing, db, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("retranslateArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("中文原文的文章应把状态落成 ok；未满足的 SQL 期望: %v", err)
	}

	if got := ai.calls.Load(); got != 0 {
		t.Errorf("中文原文不该再调模型，实际调了 %d 次", got)
	}
}

// TestProcessAndStoreArticleSkipsBlockedTranslation 被供应商拒答的文章不再补译。
//
// blocked 的意思是"重译也是同样的结果"（内容安全过滤），
// 再调一次模型只是白烧配额，状态保持 blocked 就行。
func TestProcessAndStoreArticleSkipsBlockedTranslation(t *testing.T) {
	const url = "https://example.com/blocked"

	db, mock := newMockDB(t)

	// 幂等检查：已入库
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

	// 读译文状态：blocked → 不补译
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `translation_status` FROM `articles` WHERE original_url = ?")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"translation_status"}).AddRow(TranslationStatusBlocked))

	ai := newFakeAI(t, false)

	article := models.Article{
		Title:       "English Title",
		Content:     "this is the english body",
		Summary:     "english summary",
		OriginalURL: url,
		SourceName:  "Example",
	}

	if err := ProcessAndStoreArticle(context.Background(), article, db, true, NewAIClient(ai.server.URL)); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	// 不该有任何写库（mock 没给 UPDATE 期望，多一次调用就会报错）
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("blocked 的文章不该再补译；未满足的 SQL 期望: %v", err)
	}

	if got := ai.calls.Load(); got != 0 {
		t.Errorf("blocked 的文章不该再调模型，实际调了 %d 次", got)
	}
}
