package crawler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const testAPIKey = "test-api-key"

// fakeMiniflux 模拟 Miniflux API，记录各端点的调用次数与鉴权头
type fakeMiniflux struct {
	server *httptest.Server

	mu sync.Mutex

	// /v1/entries/{id}/fetch-content 端点行为
	fetchStatus int
	fetchBody   string

	// /v1/entries/{id} 端点行为
	entryStatus int
	entryBody   string

	// 调用计数
	fetchCalls int
	entryCalls int

	// 收到的请求信息
	fetchAuthOK      bool
	entryAuthOK      bool
	fetchUpdateParam string
}

// newFakeMiniflux 启动一个假的 Miniflux 服务
func newFakeMiniflux(t *testing.T) *fakeMiniflux {
	t.Helper()

	f := &fakeMiniflux{
		fetchStatus: http.StatusOK,
		fetchBody:   `{"id":42,"content":"<p>强制抓取的全文</p>"}`,
		entryStatus: http.StatusOK,
		entryBody:   `{"id":42,"content":"<p>RSS 自带的正文</p>"}`,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/entries/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		authorized := r.Header.Get("X-Auth-Token") == testAPIKey

		if strings.HasSuffix(r.URL.Path, "/fetch-content") {
			f.fetchCalls++
			f.fetchAuthOK = authorized
			f.fetchUpdateParam = r.URL.Query().Get("update_content")
			w.WriteHeader(f.fetchStatus)
			_, _ = w.Write([]byte(f.fetchBody))
			return
		}

		f.entryCalls++
		f.entryAuthOK = authorized
		w.WriteHeader(f.entryStatus)
		_, _ = w.Write([]byte(f.entryBody))
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeMiniflux) counts() (fetchCalls, entryCalls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetchCalls, f.entryCalls
}

// TestFetchEntryContent 覆盖强制抓取与降级回退两条路径。
//
// 生产背景：大量源站（openai.com 等）有 Cloudflare 人机挑战，
// Miniflux 的 fetcher 收到 403 → fetch-content 返回 500 → 文章被丢弃。
// 降级路径必须读取 Miniflux 已存的 RSS 正文。
func TestFetchEntryContent(t *testing.T) {
	const entryID = uint64(42)

	t.Run("强制抓取成功时不触发回退", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusOK
		f.fetchBody = `{"id":42,"content":"<p>强制抓取的全文</p>"}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err != nil {
			t.Fatalf("FetchEntryContent 返回错误: %v", err)
		}

		const want = "<p>强制抓取的全文</p>"
		if got != want {
			t.Errorf("内容 = %q, 期望 %q", got, want)
		}

		fetchCalls, entryCalls := f.counts()
		if fetchCalls != 1 {
			t.Errorf("fetch-content 调用次数 = %d, 期望 1", fetchCalls)
		}
		if entryCalls != 0 {
			t.Errorf("回退端点 /v1/entries/%d 调用次数 = %d, 期望 0（主路径成功时不应回退）", entryID, entryCalls)
		}
		if !f.fetchAuthOK {
			t.Error("fetch-content 请求缺少 X-Auth-Token 鉴权头")
		}
		if f.fetchUpdateParam != "true" {
			t.Errorf("fetch-content 请求 update_content = %q, 期望 \"true\"", f.fetchUpdateParam)
		}
	})

	t.Run("强制抓取 500 时回退到已存正文", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusInternalServerError
		f.fetchBody = `{"error_message":"fetcher: blocked by Cloudflare challenge (403 status code)"}`
		f.entryStatus = http.StatusOK
		f.entryBody = `{"id":42,"title":"某篇文章","content":"<p>RSS 自带的正文</p>"}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err != nil {
			t.Fatalf("FetchEntryContent 返回错误: %v", err)
		}

		const want = "<p>RSS 自带的正文</p>"
		if got != want {
			t.Errorf("内容 = %q, 期望 %q", got, want)
		}

		fetchCalls, entryCalls := f.counts()
		if fetchCalls != 1 {
			t.Errorf("fetch-content 调用次数 = %d, 期望 1", fetchCalls)
		}
		if entryCalls != 1 {
			t.Errorf("回退端点 /v1/entries/%d 调用次数 = %d, 期望 1", entryID, entryCalls)
		}
		if !f.entryAuthOK {
			t.Error("回退请求缺少 X-Auth-Token 鉴权头")
		}
	})

	t.Run("强制抓取无 content 字段时回退到已存正文", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusOK
		f.fetchBody = `{"id":42,"title":"某篇文章"}`
		f.entryStatus = http.StatusOK
		f.entryBody = `{"id":42,"content":"<p>RSS 自带的正文</p>"}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err != nil {
			t.Fatalf("FetchEntryContent 返回错误: %v", err)
		}

		const want = "<p>RSS 自带的正文</p>"
		if got != want {
			t.Errorf("内容 = %q, 期望 %q", got, want)
		}

		if _, entryCalls := f.counts(); entryCalls != 1 {
			t.Errorf("回退端点 /v1/entries/%d 调用次数 = %d, 期望 1", entryID, entryCalls)
		}
	})

	t.Run("强制抓取返回空正文时回退到已存正文", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusOK
		f.fetchBody = `{"id":42,"content":""}`
		f.entryStatus = http.StatusOK
		f.entryBody = `{"id":42,"content":"<p>RSS 自带的正文</p>"}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err != nil {
			t.Fatalf("FetchEntryContent 返回错误: %v", err)
		}

		const want = "<p>RSS 自带的正文</p>"
		if got != want {
			t.Errorf("内容 = %q, 期望 %q", got, want)
		}

		if _, entryCalls := f.counts(); entryCalls != 1 {
			t.Errorf("回退端点 /v1/entries/%d 调用次数 = %d, 期望 1", entryID, entryCalls)
		}
	})

	t.Run("强制抓取与回退都失败时返回 fetch-content 的错误", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusInternalServerError
		f.fetchBody = `{"error_message":"fetcher: blocked by Cloudflare challenge (403 status code)"}`
		f.entryStatus = http.StatusNotFound
		f.entryBody = `{"error_message":"entry not found"}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err == nil {
			t.Fatalf("FetchEntryContent 应返回错误, 实际得到内容 %q", got)
		}
		if got != "" {
			t.Errorf("内容 = %q, 期望空字符串", got)
		}
		if !strings.Contains(err.Error(), "fetch-content") {
			t.Errorf("错误信息 %q 应能看出是 fetch-content 的失败", err.Error())
		}
		if !strings.Contains(err.Error(), "500") {
			t.Errorf("错误信息 %q 应保留 fetch-content 的 HTTP 状态码 500", err.Error())
		}
	})

	t.Run("回退拿到的正文为空时返回 fetch-content 的错误", func(t *testing.T) {
		f := newFakeMiniflux(t)
		f.fetchStatus = http.StatusInternalServerError
		f.fetchBody = `{"error_message":"fetcher: blocked by Cloudflare challenge (403 status code)"}`
		f.entryStatus = http.StatusOK
		f.entryBody = `{"id":42,"content":""}`

		client := NewMinifluxClient(f.server.URL, testAPIKey)
		got, err := client.FetchEntryContent(entryID)
		if err == nil {
			t.Fatalf("FetchEntryContent 应返回错误, 实际得到内容 %q", got)
		}
		if got != "" {
			t.Errorf("内容 = %q, 期望空字符串", got)
		}
		if !strings.Contains(err.Error(), "fetch-content") {
			t.Errorf("错误信息 %q 应能看出是 fetch-content 的失败", err.Error())
		}
	})
}
