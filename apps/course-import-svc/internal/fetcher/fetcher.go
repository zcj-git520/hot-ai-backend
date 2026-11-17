package fetcher

// FileEntry GitHub trees API 返回的单个文件条目
type FileEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"` // blob | tree | commit
	SHA  string `json:"sha"`
	Size int    `json:"size"`
	URL  string `json:"url"`
}

// TreeResponse GitHub trees API 响应
type TreeResponse struct {
	SHA       string      `json:"sha"`
	URL       string      `json:"url"`
	Tree      []FileEntry `json:"tree"`
	Truncated bool        `json:"truncated"`
}

// Fetcher 抽象，方便后续接 API / upload 模式
type Fetcher interface {
	// ListFiles 列出指定分支下所有文件路径（递归）
	ListFiles(owner, repo, branch string) ([]FileEntry, error)
	// FetchRaw 拉取单个文件原始内容
	FetchRaw(owner, repo, branch, path string) (string, error)
}
