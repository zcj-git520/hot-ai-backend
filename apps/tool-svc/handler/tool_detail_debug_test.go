package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"hot-ai-backend/internal/middleware"
)

// ---------------------------------------------------------------------------
// T31（TOOL_SVC_FAULT_BLOCK 故障注入）+ T32（TOOL_SVC_SQL_DEBUG 响应头）
// ---------------------------------------------------------------------------

const (
	dbgHeaderQueryCount  = "X-DB-Query-Count"
	dbgHeaderRelatedTime = "X-DB-Query-Time-Related-Ms"
	faultBlockEnvName    = "TOOL_SVC_FAULT_BLOCK"
)

func expectDetailMainRow(mock sqlmock.Sqlmock, slug string) {
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromSlug)).
		WithArgs(slug).
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(1, slug)...))
}

func decodeDetailData(t *testing.T, rec *httptest.ResponseRecorder) (int, map[string]json.RawMessage) {
	t.Helper()
	var raw struct {
		Code int                        `json:"code"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	return raw.Code, raw.Data
}

// T32：TOOL_SVC_SQL_DEBUG=1 时 GET /api/tools/:slug 成功响应带两个头：
// 匿名 X-DB-Query-Count=5、登录=6；X-DB-Query-Time-Related-Ms 为非负数字（毫秒）。
func TestToolDetailSQLDebugHeaders(t *testing.T) {
	t.Setenv(faultBlockEnvName, "")

	t.Run("匿名 5 条", func(t *testing.T) {
		t.Setenv(sqlDebugEnv, "1")
		h, mock := newUnorderedListTestHandler(t)
		expectDetailMainRow(mock, "chatgpt")
		expectHandlerDetailExtras(mock, 1)

		req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(dbgHeaderQueryCount); got != "5" {
			t.Errorf("%s = %q, want \"5\"", dbgHeaderQueryCount, got)
		}
		rawMs := rec.Header().Get(dbgHeaderRelatedTime)
		ms, err := strconv.ParseFloat(rawMs, 64)
		if err != nil || ms < 0 {
			t.Errorf("%s = %q, want 非负数字（err=%v）", dbgHeaderRelatedTime, rawMs, err)
		}
		// 响应体不变（仍是正常详情 JSON）
		if code, data := decodeDetailData(t, rec); code != 200 || len(data) == 0 {
			t.Errorf("body code=%d len(data)=%d", code, len(data))
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err) // 匿名恰好 5 条 SQL
		}
	})

	t.Run("登录 6 条", func(t *testing.T) {
		t.Setenv(sqlDebugEnv, "1")
		h, mock := newUnorderedListTestHandler(t)
		expectDetailMainRow(mock, "chatgpt")
		expectHandlerDetailExtras(mock, 1)
		mock.ExpectQuery(regexp.QuoteMeta(hFavSQL)).WithArgs("user-1", "1").
			WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

		req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(dbgHeaderQueryCount); got != "6" {
			t.Errorf("%s = %q, want \"6\"", dbgHeaderQueryCount, got)
		}
		ms, err := strconv.ParseFloat(rec.Header().Get(dbgHeaderRelatedTime), 64)
		if err != nil || ms < 0 {
			t.Errorf("%s = %q, want 非负数字（err=%v）", dbgHeaderRelatedTime, rec.Header().Get(dbgHeaderRelatedTime), err)
		}
		if _, data := decodeDetailData(t, rec); !strings.Contains(string(data["is_favorited"]), "true") {
			t.Errorf("is_favorited = %s, want true", data["is_favorited"])
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err) // 登录恰好 6 条 SQL
		}
	})

	t.Run("true 也开启", func(t *testing.T) {
		t.Setenv(sqlDebugEnv, "TRUE")
		h, mock := newUnorderedListTestHandler(t)
		expectDetailMainRow(mock, "chatgpt")
		expectHandlerDetailExtras(mock, 1)
		req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get(dbgHeaderQueryCount) != "5" {
			t.Errorf("status=%d count=%q", rec.Code, rec.Header().Get(dbgHeaderQueryCount))
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// T32：env 未设置 / 非开启值时不返回两个头；且不能经 HTTP query/header/cookie 打开 debug 或故障注入。
func TestToolDetailSQLDebugHeadersOffByDefault(t *testing.T) {
	t.Setenv(faultBlockEnvName, "")

	for _, envVal := range []string{"", "0", "false", "off"} {
		t.Run("env="+envVal, func(t *testing.T) {
			t.Setenv(sqlDebugEnv, envVal)
			h, mock := newUnorderedListTestHandler(t)
			expectDetailMainRow(mock, "chatgpt")
			expectHandlerDetailExtras(mock, 1)

			// 恶意尝试：query / header / cookie 均不能打开 debug 或触发故障注入
			req := httptest.NewRequest(http.MethodGet,
				"/api/tools/chatgpt?sql_debug=1&debug=1&fault_block=related_articles&fault=all&TOOL_SVC_SQL_DEBUG=1&TOOL_SVC_FAULT_BLOCK=all", nil)
			req.Header.Set("X-DB-Query-Count", "1")
			req.Header.Set("X-SQL-Debug", "1")
			req.Header.Set("X-Debug", "1")
			req.Header.Set("X-Fault-Block", "related_articles")
			req.Header.Set("TOOL_SVC_SQL_DEBUG", "1")
			req.Header.Set("TOOL_SVC_FAULT_BLOCK", "related_articles")
			req.Header.Set("Cookie", "TOOL_SVC_SQL_DEBUG=1; TOOL_SVC_FAULT_BLOCK=related_articles")

			rec := httptest.NewRecorder()
			h.ToolDetail(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
			}
			if v := rec.Header().Get(dbgHeaderQueryCount); v != "" {
				t.Errorf("%s should be absent, got %q", dbgHeaderQueryCount, v)
			}
			if v := rec.Header().Get(dbgHeaderRelatedTime); v != "" {
				t.Errorf("%s should be absent, got %q", dbgHeaderRelatedTime, v)
			}
			_, data := decodeDetailData(t, rec)
			if !strings.Contains(string(data["related_articles"]), `"id":30519`) {
				t.Errorf("related_articles should be intact（HTTP 不能注入故障）: %s", data["related_articles"])
			}
			if !strings.Contains(string(data["related_professions"]), `"name":"设计师"`) {
				t.Errorf("related_professions should be intact: %s", data["related_professions"])
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err) // 正常 5 条 SQL
			}
		})
	}
}

// T31：TOOL_SVC_FAULT_BLOCK 指定区块 → 该块 []、其它块正常、HTTP 200 + code 200；
// 多选 / all / 登录均生效；SQL 条数不变（查询照常执行后丢弃结果）。
func TestToolDetailFaultBlockEnv(t *testing.T) {
	allBlocks := []string{"related_professions", "related_articles", "related_paths", "related_chapters", "related_tools"}
	allExcept := func(empty ...string) []string {
		skip := map[string]bool{}
		for _, k := range empty {
			skip[k] = true
		}
		out := make([]string, 0, len(allBlocks))
		for _, k := range allBlocks {
			if !skip[k] {
				out = append(out, k)
			}
		}
		return out
	}

	cases := []struct {
		name         string
		env          string
		wantEmpty    []string
		wantNonEmpty []string
	}{
		{"related_professions", "related_professions", []string{"related_professions"}, allExcept("related_professions")},
		{"related_articles", "related_articles", []string{"related_articles"}, allExcept("related_articles")},
		{"related_paths 仅降级 paths", "related_paths", []string{"related_paths"}, allExcept("related_paths")},
		{"related_chapters 仅降级 chapters", "related_chapters", []string{"related_chapters"}, allExcept("related_chapters")},
		{"related_tools", "related_tools", []string{"related_tools"}, allExcept("related_tools")},
		{"逗号多选", "related_articles,related_tools", []string{"related_articles", "related_tools"}, allExcept("related_articles", "related_tools")},
		{"all", "all", allBlocks, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(faultBlockEnvName, tc.env)
			t.Setenv(sqlDebugEnv, "")
			h, mock := newUnorderedListTestHandler(t)
			expectDetailMainRow(mock, "chatgpt")
			expectHandlerDetailExtras(mock, 1)

			req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
			rec := httptest.NewRecorder()
			h.ToolDetail(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			code, data := decodeDetailData(t, rec)
			if code != 200 {
				t.Errorf("body code = %d, want 200", code)
			}
			for _, k := range tc.wantEmpty {
				if string(data[k]) != "[]" {
					t.Errorf("%s = %s, want []（降级为该区块空数组）", k, data[k])
				}
			}
			for _, k := range tc.wantNonEmpty {
				v := string(data[k])
				if v == "" || v == "[]" || v == "null" {
					t.Errorf("%s should be non-empty, got %q", k, v)
				}
			}
			// 故障注入下 SQL 仍恰好 5 条（关联查询照常执行后丢弃结果）
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}

	t.Run("登录 + 故障注入：仍 200，is_favorited 正常，SQL=6", func(t *testing.T) {
		t.Setenv(faultBlockEnvName, "related_tools")
		t.Setenv(sqlDebugEnv, "1")
		h, mock := newUnorderedListTestHandler(t)
		expectDetailMainRow(mock, "chatgpt")
		expectHandlerDetailExtras(mock, 1)
		mock.ExpectQuery(regexp.QuoteMeta(hFavSQL)).WithArgs("user-1", "1").
			WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

		req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(dbgHeaderQueryCount); got != "6" {
			t.Errorf("%s = %q, want \"6\"（故障注入不改变 SQL 条数）", dbgHeaderQueryCount, got)
		}
		code, data := decodeDetailData(t, rec)
		if code != 200 || string(data["related_tools"]) != "[]" || !strings.Contains(string(data["is_favorited"]), "true") {
			t.Errorf("code=%d related_tools=%s is_favorited=%s", code, data["related_tools"], data["is_favorited"])
		}
		if !strings.Contains(string(data["related_professions"]), `"name":"设计师"`) {
			t.Errorf("related_professions should be intact: %s", data["related_professions"])
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// id/:id 不输出 T32 调试头（规格限定 GET /api/tools/:slug）。
func TestToolDetailByIDHasNoDebugHeaders(t *testing.T) {
	t.Setenv(sqlDebugEnv, "1")
	t.Setenv(faultBlockEnvName, "all")
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromID)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(3, "notion-ai")...))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/id/3", nil)
	rec := httptest.NewRecorder()
	h.ToolDetailByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if v := rec.Header().Get(dbgHeaderQueryCount); v != "" {
		t.Errorf("id/:id should not expose %s, got %q", dbgHeaderQueryCount, v)
	}
	if v := rec.Header().Get(dbgHeaderRelatedTime); v != "" {
		t.Errorf("id/:id should not expose %s, got %q", dbgHeaderRelatedTime, v)
	}
	_, data := decodeDetailData(t, rec)
	if !strings.Contains(string(data["slug"]), "notion-ai") {
		t.Errorf("slug = %s", data["slug"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
