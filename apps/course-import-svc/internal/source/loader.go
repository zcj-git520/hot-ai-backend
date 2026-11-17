package source

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Registry 线程安全的 Source 集合
type Registry struct {
	mu   sync.RWMutex
	data map[string]*SourceConfig
}

// NewRegistry 构造 Registry
func NewRegistry(sources []*SourceConfig) *Registry {
	r := &Registry{data: make(map[string]*SourceConfig)}
	for _, s := range sources {
		if s == nil {
			continue
		}
		r.data[s.Source.ID] = s
	}
	return r
}

// Get 拉取指定 source
func (r *Registry) Get(id string) (*SourceConfig, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.data[id]
	return s, ok
}

// All 返回所有 source
func (r *Registry) All() []*SourceConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*SourceConfig, 0, len(r.data))
	for _, s := range r.data {
		out = append(out, s)
	}
	return out
}

// LoadAll 扫描 sourcesDir 中的所有 *.yaml / *.yml，加载并校验
func LoadAll(sourcesDir string) ([]*SourceConfig, error) {
	if sourcesDir == "" {
		return nil, fmt.Errorf("sources dir is empty")
	}
	st, err := os.Stat(sourcesDir)
	if err != nil {
		return nil, fmt.Errorf("stat sources dir: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", sourcesDir)
	}
	entries, err := os.ReadDir(sourcesDir)
	if err != nil {
		return nil, fmt.Errorf("read sources dir: %w", err)
	}
	out := make([]*SourceConfig, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		full := filepath.Join(sourcesDir, e.Name())
		cfg, err := loadOne(full)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[source] %s: %v\n", e.Name(), err)
			continue
		}
		out = append(out, cfg)
	}
	return out, nil
}

func loadOne(path string) (*SourceConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c SourceConfig
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("yaml unmarshal: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if !c.Source.Enabled {
		// 仍然加载，但调用方根据 Enabled 字段过滤
	}
	return &c, nil
}

// LoadAllEmbedded 从 embed.FS 中加载 sources 子目录下所有 yaml/yml
func LoadAllEmbedded(efs embed.FS, dir string) ([]*SourceConfig, error) {
	out := []*SourceConfig{}
	entries, err := efs.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read embedded sources: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		full := filepath.ToSlash(filepath.Join(dir, e.Name()))
		data, err := fs.ReadFile(efs, full)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[source-embed] %s: %v\n", e.Name(), err)
			continue
		}
		var c SourceConfig
		if err := yaml.Unmarshal(data, &c); err != nil {
			fmt.Fprintf(os.Stderr, "[source-embed] %s: %v\n", e.Name(), err)
			continue
		}
		if err := c.Validate(); err != nil {
			fmt.Fprintf(os.Stderr, "[source-embed] %s: %v\n", e.Name(), err)
			continue
		}
		out = append(out, &c)
	}
	return out, nil
}
