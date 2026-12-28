package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func newAdminTestServer(t *testing.T) *rest.Server {
	t.Helper()
	server, err := rest.NewServer(rest.RestConf{
		Host:    "127.0.0.1",
		Port:    0,
		Timeout: 3000,
	})
	if err != nil {
		t.Fatalf("rest.NewServer: %v", err)
	}
	// 服务层传 nil：只验证路由注册与参数解析，不触发 DB（非法参数在查库前返回 400）
	registerRoutes(server, nil, nil, nil)
	return server
}

// TestToolRoutesRegistered T14 新路由 + 既有审核路由全部注册成功（无重复/无 panic）。
func TestToolRoutesRegistered(t *testing.T) {
	server := newAdminTestServer(t)
	got := map[string]int{}
	for _, r := range server.Routes() {
		got[r.Method+" "+r.Path]++
	}
	want := []string{
		"GET /api/admin/tools",
		"POST /api/admin/tools",
		"GET /api/admin/tools/pending",
		"GET /api/admin/tools/:id",
		"PUT /api/admin/tools/:id",
		"DELETE /api/admin/tools/:id",
		"GET /api/admin/tools/:id/relations",
		"PUT /api/admin/tools/:id/relations",
		"POST /api/admin/tools/:id/articles/:article_id/confirm",
		"POST /api/admin/tools/:id/approve",
		"POST /api/admin/tools/:id/reject",
		"POST /api/admin/tools/:id/request-revision",
		"POST /api/admin/tools/:id/online",
		"POST /api/admin/tools/:id/offline",
	}
	for _, r := range want {
		if got[r] != 1 {
			t.Errorf("路由 %q 注册次数 = %d, 期望 1", r, got[r])
		}
	}
}

// TestToolRoutesDispatch 用「非法参数 → 400、不查库」的请求确认每个新路由命中正确 handler
// （未注册会 404 或 405；多参数路由若取参错位会变成 invalid id value）。
func TestToolRoutesDispatch(t *testing.T) {
	types.SetupErrorHandler("admin-svc-route-test")
	t.Cleanup(func() { httpx.SetErrorHandlerCtx(nil) })

	cases := []struct {
		method  string
		path    string
		body    string
		wantMsg string
	}{
		{http.MethodPost, "/api/admin/tools", `{}`, "invalid name value"},
		{http.MethodGet, "/api/admin/tools/abc", "", "invalid id value"},
		{http.MethodPut, "/api/admin/tools/abc", `{}`, "invalid id value"},
		{http.MethodDelete, "/api/admin/tools/abc", "", "invalid id value"},
		{http.MethodGet, "/api/admin/tools/abc/relations", "", "invalid id value"},
		{http.MethodPut, "/api/admin/tools/abc/relations", `{}`, "invalid id value"},
		{http.MethodPost, "/api/admin/tools/5/articles/abc/confirm", "", "invalid article_id value"},
		{http.MethodPost, "/api/admin/tools/abc/approve", "", "invalid id value"},
		{http.MethodPost, "/api/admin/tools/abc/reject", "", "invalid id value"},
		{http.MethodPost, "/api/admin/tools/abc/request-revision", "", "invalid id value"},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			server := newAdminTestServer(t)
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			if c.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
			}
			var env struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("响应不是 JSON: %v (body=%s)", err, rec.Body.String())
			}
			if env.Code != 400 || env.Message != c.wantMsg {
				t.Errorf("body = %s, want {code:400,message:%q}", rec.Body.String(), c.wantMsg)
			}
		})
	}

	// 既有 GET /api/admin/tools/:id 不能把 /pending 吃掉：pending 走列表 handler（会查库），
	// 不在本测试触发；这里断言 /api/admin/tools/abc 命中 :id 分支。
}
