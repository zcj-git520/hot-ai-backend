package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"hot-ai-backend/apps/course-import-svc/internal/fetcher"
	"hot-ai-backend/apps/course-import-svc/internal/parser"
	"hot-ai-backend/apps/course-import-svc/internal/source"

	"hot-ai-backend/internal/database"

	"gorm.io/gorm"
)

// SyncStats 同步统计
type SyncStats struct {
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Deleted   int      `json:"deleted"`
	Preserved int      `json:"preserved"`
	Failed    int      `json:"failed"`
	FailedPaths []string `json:"failed_paths,omitempty"`
}

// SyncResult 同步结果
type SyncResult struct {
	SourceID   string    `json:"source_id"`
	Status     string    `json:"status"` // success | partial | failed
	Stats      SyncStats `json:"stats"`
	DurationMs int64     `json:"duration_ms"`
	LogID      int64     `json:"log_id"`
}

// TriggerType 同步触发类型
type TriggerType string

const (
	TriggerManual    TriggerType = "manual"
	TriggerScheduled TriggerType = "scheduled"
)

// Syncer 同步服务
type Syncer struct {
	registry *source.Registry
	fetcher  fetcher.Fetcher
}

// New 构造
func New(reg *source.Registry, f fetcher.Fetcher) *Syncer {
	return &Syncer{registry: reg, fetcher: f}
}

// Sync 触发一次同步
func (s *Syncer) Sync(ctx context.Context, sourceID string, trigger TriggerType, operator string) (*SyncResult, error) {
	cfg, ok := s.registry.Get(sourceID)
	if !ok {
		return nil, fmt.Errorf("source %q not found", sourceID)
	}
	if !cfg.Source.Enabled {
		return nil, fmt.Errorf("source %q disabled", sourceID)
	}

	startedAt := time.Now()
	logID, err := insertLog(cfg.Source.ID, string(trigger), "running", startedAt, operator)
	if err != nil {
		return nil, fmt.Errorf("insert log: %w", err)
	}

	res, err := s.doSync(ctx, cfg, trigger, operator)
	dur := time.Since(startedAt)

	if err != nil {
		_ = updateLogFailure(logID, dur, err.Error())
		return nil, err
	}

	res.LogID = logID
	res.DurationMs = dur.Milliseconds()
	res.SourceID = cfg.Source.ID

	finalStatus := "success"
	if res.Stats.Failed > 0 {
		finalStatus = "partial"
	}
	_ = updateLogSuccess(logID, dur, finalStatus, &res.Stats)
	res.Status = finalStatus
	return res, nil
}

// doSync 真正执行同步
func (s *Syncer) doSync(ctx context.Context, cfg *source.SourceConfig, _ TriggerType, _ string) (*SyncResult, error) {
	if cfg.Source.Type != "github" {
		return nil, fmt.Errorf("unsupported source type %q", cfg.Source.Type)
	}
	gh := cfg.Github
	branch := cfg.BranchOrDefault()

	stats := SyncStats{}

	// 1) 拉文件树
	tree, err := s.fetcher.ListFiles(gh.Owner, gh.Repo, branch)
	if err != nil {
		return nil, fmt.Errorf("list tree: %w", err)
	}

	// 2) 过滤章节目录
	pattern, perr := regexpCompileFromYaml(cfg.Chapter.Pattern)
	if perr != nil {
		return nil, fmt.Errorf("invalid chapter pattern: %w", perr)
	}
	prefix := cfg.RawPrefix()

	type cand struct {
		Path  string
		Order int
	}
	var cands []cand
	for _, e := range tree {
		if e.Type != "blob" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(e.Path, prefix) {
			continue
		}
		base := e.Path[strings.LastIndex(e.Path, "/")+1:]
		// 模式可匹配 basename 或完整路径（如 \d+-X/README.md）
		matchTarget := base
		if base == "README.md" || base == "index.md" {
			matchTarget = e.Path
		}
		if !pattern.MatchString(matchTarget) {
			continue
		}
		ord := parser.ParseFilenameOrder(base)
		cands = append(cands, cand{Path: e.Path, Order: ord})
	}
	if len(cands) == 0 {
		// 没匹配到章节，保留 path 但不报错（视为空 sync）
		return &SyncResult{Stats: stats}, nil
	}

	// 排序：带 order 的优先，order=-1 按文件名字典序
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Order != cands[j].Order {
			if cands[i].Order == -1 {
				return false
			}
			if cands[j].Order == -1 {
				return true
			}
			return cands[i].Order < cands[j].Order
		}
		return cands[i].Path < cands[j].Path
	})
	// 重新分配 order 兜底（确保连续 1..n）
	for i := range cands {
		cands[i].Order = i + 1
	}

	// 3) 并发拉每个章节的 raw
	type fetched struct {
		cand cand
		ch   parser.ParsedChapter
		err  error
	}
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	results := make([]fetched, len(cands))
	for i, c := range cands {
		i, c := i, c
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			body, err := s.fetcher.FetchRaw(gh.Owner, gh.Repo, branch, c.Path)
			if err != nil {
				results[i] = fetched{cand: c, err: err}
				return
			}
			titleFallback := parser.TitleFromFilename(c.Path[strings.LastIndex(c.Path, "/")+1:])
			pch := parser.ParseChapter(body, titleFallback, cfg.Chapter.ExternalLinks.SectionMarker)
			results[i] = fetched{cand: c, ch: pch}
		}()
	}
	wg.Wait()

	// 4) UPSERT path
	db := database.GetDB()
	pathID, created, err := upsertPath(db, cfg)
	if err != nil {
		return nil, fmt.Errorf("upsert path: %w", err)
	}
	if created {
		stats.Created++
	} else {
		stats.Updated++
	}

	// 5) 章节 diff
	existing, err := listChaptersBySourceChapterKey(db, pathID)
	if err != nil {
		return nil, fmt.Errorf("list chapters: %w", err)
	}
	sourceKeys := make(map[string]struct{}, len(results))
	for i, r := range results {
		_ = i
		if r.err != nil {
			stats.Failed++
			stats.FailedPaths = append(stats.FailedPaths, r.cand.Path)
			continue
		}
		key := r.cand.Path // 用相对路径作为 source_chapter_key
		sourceKeys[key] = struct{}{}

		newSys := map[string]interface{}{
			"title":          r.ch.Title,
			"content":        r.ch.Body,
			"video_url":      "",
			"external_links": marshalJSON(r.ch.ExternalLinks),
		}
		hash := sha256Hex(r.ch.Body)

		oldCh, existed := existing[key]
		if !existed {
			if err := insertChapter(db, pathID, key, r.cand.Order, cfg, newSys, hash); err != nil {
				stats.Failed++
				stats.FailedPaths = append(stats.FailedPaths, r.cand.Path)
				continue
			}
			stats.Created++
			continue
		}
		// 已存在：仅当 hash 不一致时更新系统字段
		if oldCh.ContentHash == hash {
			stats.Preserved++
			continue
		}
		if err := updateChapterSystemFields(db, oldCh.ID, cfg, newSys, hash); err != nil {
			stats.Failed++
			stats.FailedPaths = append(stats.FailedPaths, r.cand.Path)
			continue
		}
		// preserve_fields 保留不动，所以不参与本次更新
		stats.Updated++
	}

	// 6) 软删：源里没有但 DB 存在的章节 -> status=2
	softDeleted := 0
	for key, oldCh := range existing {
		if _, ok := sourceKeys[key]; ok {
			continue
		}
		if err := softDeleteChapter(db, oldCh.ID); err == nil {
			softDeleted++
		}
	}
	stats.Deleted = softDeleted

	return &SyncResult{Stats: stats}, nil
}

// --- helpers below ---

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func marshalJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func insertLog(sourceID, triggerType, status string, startedAt time.Time, operator string) (int64, error) {
	db := database.GetDB()
	res := db.Exec(`INSERT INTO course_sync_log (source_id, trigger_type, status, started_at, operator)
	    VALUES (?, ?, ?, ?, ?)`,
		sourceID, triggerType, status, startedAt, operator)
	if res.Error != nil {
		return 0, res.Error
	}
	// 自增 ID 用 LastInsertId 在 Exec 结果上不可用；再 SELECT 一次
	var newID int64
	if err := db.Raw(`SELECT LAST_INSERT_ID()`).Scan(&newID).Error; err != nil {
		return 0, err
	}
	if newID == 0 {
		// fallback: SELECT MAX
		_ = db.Raw(`SELECT COALESCE(MAX(id), 0) FROM course_sync_log`).Scan(&newID).Error
	}
	return newID, nil
}

func updateLogSuccess(logID int64, dur time.Duration, status string, stats *SyncStats) error {
	db := database.GetDB()
	statsJSON, _ := json.Marshal(stats)
	finishedAt := time.Now()
	res := db.Exec(`UPDATE course_sync_log
	    SET status=?, finished_at=?, duration_ms=?, stats=?
	    WHERE id=?`, status, finishedAt, dur.Milliseconds(), string(statsJSON), logID)
	return res.Error
}

func updateLogFailure(logID int64, dur time.Duration, errMsg string) error {
	db := database.GetDB()
	finishedAt := time.Now()
	res := db.Exec(`UPDATE course_sync_log
	    SET status='failed', finished_at=?, duration_ms=?, error_message=?
	    WHERE id=?`, finishedAt, dur.Milliseconds(), truncateStr(errMsg, 4000), logID)
	return res.Error
}

func upsertPath(db *gorm.DB, cfg *source.SourceConfig) (pathID uint, created bool, err error) {
	type pathRow struct {
		ID         uint
		SourceID   *string
		LastSynced *time.Time
	}
	var row pathRow
	q := db.Raw(`SELECT id, source_id, last_synced_at FROM learning_paths WHERE source_id = ? LIMIT 1`, cfg.Source.ID).Scan(&row)
	if q.Error != nil {
		return 0, false, q.Error
	}

	slug := cfg.SlugFromSource()
	now := time.Now()
	sourceMeta, _ := json.Marshal(map[string]interface{}{
		"source_name": cfg.Source.Name,
		"source_url":  fmt.Sprintf("https://github.com/%s/%s", cfg.Github.Owner, cfg.Github.Repo),
		"branch":      cfg.BranchOrDefault(),
	})

	if row.ID == 0 {
		// 新建（INSERT）
		res := db.Exec(`INSERT INTO learning_paths
		    (title, slug, icon, description, difficulty, level_label,
		     estimated_days, estimated_hours, chapter_count, cover_image,
		     is_featured, is_active, sort_order, status, published_at,
		     source_id, source_url, source_meta, last_synced_at, created_at, updated_at)
		    VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, 0, 1, 0, 1, ?, ?, ?, ?, ?, NOW(), NOW())`,
			cfg.Path.Title,
			slug,
			"📘",
			cfg.Path.Description,
			cfg.Path.Difficulty,
			difficultyLabel(cfg.Path.Difficulty),
			30,
			ifZero(cfg.Path.EstimatedHours, 60),
			cfg.Path.CoverImage,
			now,
			cfg.Source.ID,
			fmt.Sprintf("https://github.com/%s/%s", cfg.Github.Owner, cfg.Github.Repo),
			string(sourceMeta),
			now,
		)
		if res.Error != nil {
			return 0, false, res.Error
		}
		var newID uint
		if err := db.Raw(`SELECT LAST_INSERT_ID()`).Scan(&newID).Error; err != nil {
			return 0, false, err
		}
		if newID == 0 {
			return 0, false, fmt.Errorf("insert path ok but LAST_INSERT_ID is 0")
		}
		return newID, true, nil
	}

	// 已存在：元信息字段首次/后续覆盖；path_id 不变
	res := db.Exec(`UPDATE learning_paths
	    SET description=?, difficulty=?, level_label=?, estimated_hours=?, cover_image=?,
	        source_url=?, source_meta=?, last_synced_at=?, updated_at=NOW()
	    WHERE id=?`,
		cfg.Path.Description,
		cfg.Path.Difficulty,
		difficultyLabel(cfg.Path.Difficulty),
		ifZero(cfg.Path.EstimatedHours, 60),
		cfg.Path.CoverImage,
		fmt.Sprintf("https://github.com/%s/%s", cfg.Github.Owner, cfg.Github.Repo),
		string(sourceMeta),
		now,
		row.ID,
	)
	if res.Error != nil {
		return 0, false, res.Error
	}
	return row.ID, false, nil
}

func listChaptersBySourceChapterKey(db *gorm.DB, pathID uint) (map[string]existingChapter, error) {
	type row struct {
		ID                uint
		SourceChapterKey  *string
		ContentHash       *string
	}
	var rows []row
	if err := db.Raw(`SELECT id, source_chapter_key, content_hash FROM path_chapters WHERE path_id = ?`,
		pathID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]existingChapter)
	for _, r := range rows {
		key := ""
		if r.SourceChapterKey != nil {
			key = *r.SourceChapterKey
		}
		hash := ""
		if r.ContentHash != nil {
			hash = *r.ContentHash
		}
		out[key] = existingChapter{ID: r.ID, ContentHash: hash}
	}
	return out, nil
}

type existingChapter struct {
	ID          uint
	ContentHash string
}

func insertChapter(db *gorm.DB, pathID uint, key string, order int, cfg *source.SourceConfig, sys map[string]interface{}, hash string) error {
	title, _ := sys["title"].(string)
	content, _ := sys["content"].(string)
	videoURL, _ := sys["video_url"].(string)
	extLinks, _ := sys["external_links"].(string)
	slug := source.BuildSlugForChapter(strings.TrimSuffix(key, ".md"))
	res := db.Exec(`INSERT INTO path_chapters
	    (path_id, title, slug, description, content_type, content, video_url, external_links,
	     estimated_hours, order_index, is_free, status, source_chapter_key, content_hash,
	     access_level, created_at, updated_at)
	    VALUES (?, ?, ?, '', 'article', ?, ?, ?, 1, ?, 1, 1, ?, ?, 2, NOW(), NOW())`,
		pathID, title, slug, content, videoURL, extLinks, order, key, hash)
	return res.Error
}

func updateChapterSystemFields(db *gorm.DB, id uint, cfg *source.SourceConfig, sys map[string]interface{}, hash string) error {
	title, _ := sys["title"].(string)
	content, _ := sys["content"].(string)
	videoURL, _ := sys["video_url"].(string)
	extLinks, _ := sys["external_links"].(string)
	res := db.Exec(`UPDATE path_chapters SET title=?, content=?, video_url=?, external_links=?, content_hash=?, updated_at=NOW() WHERE id=?`,
		title, content, videoURL, extLinks, hash, id)
	return res.Error
}

func softDeleteChapter(db *gorm.DB, id uint) error {
	return db.Exec(`UPDATE path_chapters SET status=2, updated_at=NOW() WHERE id=?`, id).Error
}

func difficultyLabel(d string) string {
	switch d {
	case "beginner":
		return "入门"
	case "intermediate":
		return "进阶"
	case "advanced":
		return "高级"
	}
	return "入门"
}

func ifZero(v, fallback int) int {
	if v <= 0 {
		return fallback
	}
	return v
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
