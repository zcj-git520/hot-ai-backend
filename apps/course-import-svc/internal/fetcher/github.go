package fetcher

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// GitHubFetcher 默认 Fetcher 实现
type GitHubFetcher struct {
	token       string
	timeoutSec  int
	maxRetries  int
	concurrency int
	client      *http.Client
}

// NewGitHubFetcher 构造
func NewGitHubFetcher(token string, timeoutSec, maxRetries, concurrency int) *GitHubFetcher {
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if maxRetries <= 0 {
		maxRetries = 3
	}
	if concurrency <= 0 {
		concurrency = 5
	}
	return &GitHubFetcher{
		token:       token,
		timeoutSec:  timeoutSec,
		maxRetries:  maxRetries,
		concurrency: concurrency,
		client: &http.Client{
			Timeout: time.Duration(timeoutSec) * time.Second,
		},
	}
}

// ListFiles 拉取完整文件树
func (f *GitHubFetcher) ListFiles(owner, repo, branch string) ([]FileEntry, error) {
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/git/trees/%s?recursive=1",
		owner, repo, branch)
	var resp TreeResponse
	if err := f.doJSON("GET", url, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Truncated {
		// 大型仓库会截断；v1 容忍：返回的部分文件即可
		// 实际生产可改走 Contents API 分页补全；这里直接返回
		fmt.Printf("[fetcher] warning: tree truncated for %s/%s@%s\n", owner, repo, branch)
	}
	return resp.Tree, nil
}

// FetchRaw 拉取 raw 文件内容
func (f *GitHubFetcher) FetchRaw(owner, repo, branch, path string) (string, error) {
	url := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s",
		owner, repo, branch, strings.TrimPrefix(path, "/"))
	var body string
	if err := f.doJSON("GET", url, nil, &body); err != nil {
		return "", err
	}
	return body, nil
}

func (f *GitHubFetcher) doJSON(method, url string, body io.Reader, out interface{}) error {
	var lastErr error
	for attempt := 0; attempt < f.maxRetries; attempt++ {
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "course-import-svc/1.0")
		req.Header.Set("Accept", "application/vnd.github.v3+json, text/plain")
		if f.token != "" {
			req.Header.Set("Authorization", "Bearer "+f.token)
		}
		resp, err := f.client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 200 {
			// out 是 *string（raw）或 *TreeResponse（json）
			if s, ok := out.(*string); ok {
				*s = string(data)
				return nil
			}
			return json.Unmarshal(data, out)
		}
		// 4xx 不重试（除非 429 限流）
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("github status %d: %s", resp.StatusCode, string(data)[:min(200, len(data))])
			time.Sleep(time.Duration(attempt+1) * 800 * time.Millisecond)
			continue
		}
		return fmt.Errorf("github status %d: %s", resp.StatusCode, string(data)[:min(200, len(data))])
	}
	return fmt.Errorf("github request failed after %d retries: %w", f.maxRetries, lastErr)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
