package repository

import (
	"database/sql"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hot-ai-backend/internal/models"

	"github.com/zeromicro/go-zero/core/logx"
)

// 工具详情（GET /api/tools/:slug、GET /api/tools/id/:id）仓储实现（T6）。
//
// 口径（PRD §7.2/§9.19）：
//   - 主查询 WHERE slug|id = ? AND status=1 AND is_online=1 AND deleted_at IS NULL；不存在/下线/已删 →
//     ErrToolNotFound（service 映射为 HTTP 404 JSON {"code":404,"message":"tool not found"}）。
//   - 只读：不再有 view_count+1 的 UPDATE（GET 不改 view_count、不刷新 updated_at）。
//   - 不读旧 tools.popularity / tools.tags 列；tags/tag_slugs 在主查询里用 GROUP_CONCAT 子查询取回
//     （与列表同口径：tool_tag_relations JOIN tool_tags，按 tag_id ASC；不额外占 SQL 条数）。
//   - SQL 条数固定：未登录 5 条 = 主查询(含 tags) + related_professions + related_articles
//     + related_paths/related_chapters(合并 1 条) + related_tools；
//     已登录 6 条 = 上 5 条 + favorites（is_favorited）。
//   - 4 个关联查询 goroutine + sync.WaitGroup 并发执行；单区块失败只记日志、降级为 []，
//     不影响其它区块、不返回 error（详情主体照常 200）。不使用 UNION。

// ErrToolNotFound 工具不存在 / 已下线 / 已软删（service 转为 404）。
var ErrToolNotFound = errors.New("tool not found")

// toolDetailActiveWhere 详情「在线」过滤（与列表口径一致）。
const toolDetailActiveWhere = "tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL"

// tagGroupConcatSep GROUP_CONCAT 分隔符：SQL 字面量 '\t'（MySQL/MariaDB 字符串里 \t = 制表符）。
// 标签名 / slug 不含制表符，按单个制表符切分可保证 tags 与 tag_slugs 按位等长。
const tagGroupConcatSep = "\t"

const toolDetailTagNamesExpr = "(SELECT GROUP_CONCAT(tt.name ORDER BY tr.tag_id ASC SEPARATOR '\\t') " +
	"FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id)"

const toolDetailTagSlugsExpr = "(SELECT GROUP_CONCAT(tt.slug ORDER BY tr.tag_id ASC SEPARATOR '\\t') " +
	"FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id)"

// toolDetailSelectColumns 详情主查询列 = 与列表同口径的 29 列（toolListSelectColumns）+ 内联 tags/tag_slugs 两列。
const toolDetailSelectColumns = toolListSelectColumns + ", " +
	toolDetailTagNamesExpr + " AS tag_names, " + toolDetailTagSlugsExpr + " AS tag_slugs"

// sqlScanner *sql.Row / *sql.Rows 的公共 Scan 约束。
type sqlScanner interface {
	Scan(dest ...interface{}) error
}

// scanToolDetail 按 toolDetailSelectColumns 的顺序扫描一行（29 列 + tag_names + tag_slugs）。
// tags / tag_slugs 由 GROUP_CONCAT 结果按制表符切分；NULL/空 → []（非 nil）。
func scanToolDetail(scanner sqlScanner) (*models.Tool, error) {
	var (
		tool     models.Tool
		h        toolScanHolders
		tagNames sql.NullString
		tagSlugs sql.NullString
	)
	dest := append(toolScanDest(&tool, &h), &tagNames, &tagSlugs)
	if err := scanner.Scan(dest...); err != nil {
		return nil, err
	}
	applyToolScanHolders(&tool, &h)
	tool.Tags = splitGroupConcat(tagNames)
	tool.TagSlugs = splitGroupConcat(tagSlugs)
	if len(tool.TagSlugs) != len(tool.Tags) {
		// 理论上不会发生（两个子查询同表同序）；防御性对齐：以较短者为准，保证按位等长
		n := len(tool.Tags)
		if len(tool.TagSlugs) < n {
			n = len(tool.TagSlugs)
		}
		tool.Tags = tool.Tags[:n]
		tool.TagSlugs = tool.TagSlugs[:n]
	}
	return &tool, nil
}

// splitGroupConcat 把 GROUP_CONCAT 结果切成非 nil 字符串切片（NULL/空 → []）。
func splitGroupConcat(raw sql.NullString) []string {
	out := make([]string, 0)
	if !raw.Valid || raw.String == "" {
		return out
	}
	return append(out, strings.Split(raw.String, tagGroupConcatSep)...)
}

// GetToolDetailBySlug 详情主查询（slug）。
func (r *ToolRepository) GetToolDetailBySlug(slug string) (*models.Tool, error) {
	query := "SELECT " + toolDetailSelectColumns + " FROM tools " +
		"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
		"WHERE tools.slug = ? AND " + toolDetailActiveWhere + " LIMIT 1"
	tool, err := scanToolDetail(r.db.QueryRow(query, slug))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrToolNotFound
		}
		logx.Errorf("Query tool detail by slug error: %v", err)
		return nil, err
	}
	return tool, nil
}

// GetToolDetailByID 详情主查询（id；id=20 已删 → 无行 → ErrToolNotFound → 404）。
func (r *ToolRepository) GetToolDetailByID(id uint) (*models.Tool, error) {
	query := "SELECT " + toolDetailSelectColumns + " FROM tools " +
		"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
		"WHERE tools.id = ? AND " + toolDetailActiveWhere + " LIMIT 1"
	tool, err := scanToolDetail(r.db.QueryRow(query, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrToolNotFound
		}
		logx.Errorf("Query tool detail by id error: %v", err)
		return nil, err
	}
	return tool, nil
}

// ToolDetailExtras 详情关联区块（字段恒非 nil；单区块失败只把该块降级为 []）。
type ToolDetailExtras struct {
	RelatedProfessions []models.ToolRelatedProfession
	RelatedArticles    []models.ToolRelatedArticle
	RelatedPaths       []models.ToolRelatedPath
	RelatedChapters    []models.ToolRelatedChapter
	RelatedTools       []models.ToolRelatedTool
	// IsFavorited 仅登录（userID != ""）时设置；匿名保持 nil → JSON 不含该键（与列表一致）。
	IsFavorited *bool

	// —— 调试统计（T32：仅 TOOL_SVC_SQL_DEBUG=1 时由 handler 写响应头；不影响响应体）——
	// SQLCount 本次 extras 执行/尝试的 SQL 条数 = 4 个关联区块 + 登录时 favorites 1 条（4 或 5）。
	SQLCount int
	// RelatedQueryTime 4 个关联查询（professions / articles / paths+chapters / tools）累计执行耗时（不含 favorites）。
	RelatedQueryTime time.Duration
}

// 故障注入环境变量（T31）：只从进程环境读取（默认关，空串=不注入），不接受 HTTP query/header/cookie 触发。
// 取值（逗号分隔多个，大小写不敏感，未知值忽略）：related_professions / related_articles /
// related_paths / related_chapters / related_tools；all = 全部 5 个区块。
// 用于验收 9.16「单区块查询失败只降级该区块、其余正常、HTTP 200」。
const faultBlockEnv = "TOOL_SVC_FAULT_BLOCK"

// detailFaults 解析后的故障区块开关。
type detailFaults struct {
	professions bool
	articles    bool
	paths       bool
	chapters    bool
	tools       bool
}

// parseDetailFaults 解析 TOOL_SVC_FAULT_BLOCK（逗号分隔、忽略空白与未知值；all → 全部区块）。
func parseDetailFaults(raw string) detailFaults {
	var f detailFaults
	for _, part := range strings.Split(raw, ",") {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "all":
			return detailFaults{professions: true, articles: true, paths: true, chapters: true, tools: true}
		case "related_professions":
			f.professions = true
		case "related_articles":
			f.articles = true
		case "related_paths":
			f.paths = true
		case "related_chapters":
			f.chapters = true
		case "related_tools":
			f.tools = true
		}
	}
	return f
}

// NewToolDetailExtras 返回各 related_* 已初始化为非 nil 空切片的 extras。
func NewToolDetailExtras() ToolDetailExtras {
	return ToolDetailExtras{
		RelatedProfessions: make([]models.ToolRelatedProfession, 0),
		RelatedArticles:    make([]models.ToolRelatedArticle, 0),
		RelatedPaths:       make([]models.ToolRelatedPath, 0),
		RelatedChapters:    make([]models.ToolRelatedChapter, 0),
		RelatedTools:       make([]models.ToolRelatedTool, 0),
	}
}

// GetToolDetailExtras 并发执行 4 个关联区块查询（+ 登录时 1 条 favorites）。
// 每块独立错误处理：失败只记日志并保留 []，不影响其它块、不向上返回 error。
// SQL 条数：匿名 4 条、已登录 5 条（另有主查询 1 条在调用前执行）；同时累计 SQLCount / RelatedQueryTime（T32）。
// 故障注入（T31，TOOL_SVC_FAULT_BLOCK）：对应区块查询照常执行（保证 SQL 条数不变），但结果被丢弃 →
// 该块降级 []、其它块正常；paths/chapters 共用 1 条 SQL，按区块分别丢弃。
func (r *ToolRepository) GetToolDetailExtras(toolID uint, userID string) ToolDetailExtras {
	extras := NewToolDetailExtras()
	faults := parseDetailFaults(os.Getenv(faultBlockEnv))

	var (
		wg           sync.WaitGroup
		sqlCount     int32
		relatedNanos int64
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		start := time.Now()
		rows, err := r.GetToolRelatedProfessions(toolID)
		atomic.AddInt64(&relatedNanos, int64(time.Since(start)))
		atomic.AddInt32(&sqlCount, 1)
		if err != nil {
			logx.Errorf("detail related_professions failed tool_id=%d: %v", toolID, err)
			return
		}
		if faults.professions {
			logx.Errorf("detail related_professions fault-injected by %s tool_id=%d", faultBlockEnv, toolID)
			return
		}
		extras.RelatedProfessions = rows
	}()
	go func() {
		defer wg.Done()
		start := time.Now()
		rows, err := r.GetToolRelatedArticles(toolID)
		atomic.AddInt64(&relatedNanos, int64(time.Since(start)))
		atomic.AddInt32(&sqlCount, 1)
		if err != nil {
			logx.Errorf("detail related_articles failed tool_id=%d: %v", toolID, err)
			return
		}
		if faults.articles {
			logx.Errorf("detail related_articles fault-injected by %s tool_id=%d", faultBlockEnv, toolID)
			return
		}
		extras.RelatedArticles = rows
	}()
	go func() {
		defer wg.Done()
		start := time.Now()
		paths, chapters, err := r.GetToolRelatedPathsAndChapters(toolID)
		atomic.AddInt64(&relatedNanos, int64(time.Since(start)))
		atomic.AddInt32(&sqlCount, 1)
		if err != nil {
			logx.Errorf("detail related_paths/chapters failed tool_id=%d: %v", toolID, err)
			return
		}
		// paths/chapters 共用 1 条 SQL：故障注入按区块分别降级（对应块置 []，另一块保留）
		if faults.paths {
			logx.Errorf("detail related_paths fault-injected by %s tool_id=%d", faultBlockEnv, toolID)
			paths = make([]models.ToolRelatedPath, 0)
		}
		if faults.chapters {
			logx.Errorf("detail related_chapters fault-injected by %s tool_id=%d", faultBlockEnv, toolID)
			chapters = make([]models.ToolRelatedChapter, 0)
		}
		extras.RelatedPaths = paths
		extras.RelatedChapters = chapters
	}()
	go func() {
		defer wg.Done()
		start := time.Now()
		rows, err := r.GetToolRelatedTools(toolID)
		atomic.AddInt64(&relatedNanos, int64(time.Since(start)))
		atomic.AddInt32(&sqlCount, 1)
		if err != nil {
			logx.Errorf("detail related_tools failed tool_id=%d: %v", toolID, err)
			return
		}
		if faults.tools {
			logx.Errorf("detail related_tools fault-injected by %s tool_id=%d", faultBlockEnv, toolID)
			return
		}
		extras.RelatedTools = rows
	}()

	if userID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fav := false
			v, err := r.IsToolFavorited(userID, toolID)
			atomic.AddInt32(&sqlCount, 1)
			if err != nil {
				// 收藏查询失败降级为 false（登录时 is_favorited 键始终存在且为 boolean）
				logx.Errorf("detail is_favorited failed tool_id=%d: %v", toolID, err)
			} else {
				fav = v
			}
			extras.IsFavorited = &fav
		}()
	}

	wg.Wait()
	extras.SQLCount = int(atomic.LoadInt32(&sqlCount))
	extras.RelatedQueryTime = time.Duration(atomic.LoadInt64(&relatedNanos))
	return extras
}

// GetToolRelatedProfessions 详情 related_professions：全量适用职业（professions.status=1）。
// ORDER BY ptr.sort_order ASC, ptr.id ASC。恒返回非 nil 切片。
func (r *ToolRepository) GetToolRelatedProfessions(toolID uint) ([]models.ToolRelatedProfession, error) {
	query := "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 " +
		"ORDER BY ptr.sort_order ASC, ptr.id ASC"

	rows, err := r.db.Query(query, toolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.ToolRelatedProfession, 0)
	for rows.Next() {
		var item models.ToolRelatedProfession
		if err := rows.Scan(&item.ID, &item.Name, &item.Slug, &item.RiskLevel, &item.RiskScore, &item.SceneLabel, &item.Reason); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// toolRelatedArticleLimit 详情 related_articles 最多返回的最新文章数。
const toolRelatedArticleLimit = 5

// GetToolRelatedArticles 详情 related_articles：最新 5 篇已发布文章（articles.status=1）。
// 来源名取 sources.name（articles.source_id = sources.id），无来源时为 ”。
// ORDER BY a.published_at DESC, a.id DESC LIMIT 5。恒返回非 nil 切片。
func (r *ToolRepository) GetToolRelatedArticles(toolID uint) ([]models.ToolRelatedArticle, error) {
	query := "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
		"LEFT JOIN sources s ON s.id = a.source_id " +
		"WHERE r.tool_id = ? " +
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"

	rows, err := r.db.Query(query, toolID, toolRelatedArticleLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.ToolRelatedArticle, 0)
	for rows.Next() {
		var item models.ToolRelatedArticle
		if err := rows.Scan(&item.ID, &item.Title, &item.SourceName, &item.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetToolRelatedPathsAndChapters 详情 related_paths（pt.chapter_id=0）+ related_chapters（chapter_id<>0）：
// 同属 path_tool_relation，用 1 条 SQL 取回后按 chapter_id 拆成两个区块（保证整页 SQL 条数 5/6，不 UNION）。
//
//   - 路径/章节都要求所属学习路径已发布：JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1；
//   - 章节行 LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1，pc.id 为空（章节不存在/未发布）则丢弃；
//   - related_paths 排序：pt.sort_order ASC, lp.id ASC；
//   - related_chapters 排序：pt.path_id ASC, pt.sort_order ASC, pt.id ASC。
//
// 两个切片恒非 nil。
func (r *ToolRepository) GetToolRelatedPathsAndChapters(toolID uint) ([]models.ToolRelatedPath, []models.ToolRelatedChapter, error) {
	query := "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt " +
		"JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? " +
		"ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"

	rows, err := r.db.Query(query, toolID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	type pathRow struct {
		pathID    uint
		title     string
		slug      string
		note      string
		sortOrder int
	}
	type chapterRow struct {
		chapterID  uint
		pathID     uint
		pathTitle  string
		title      string
		orderIndex int
		note       string
		sortOrder  int
		relationID uint
	}

	pathRows := make([]pathRow, 0)
	chapterRows := make([]chapterRow, 0)
	for rows.Next() {
		var (
			chapterID    int
			relationID   uint
			note         string
			sortOrder    int
			pathID       uint
			pathTitle    string
			pathSlug     string
			chapterRowID sql.NullInt64
			chapterTitle sql.NullString
			chapterOrder sql.NullInt64
		)
		if err := rows.Scan(&chapterID, &relationID, &note, &sortOrder,
			&pathID, &pathTitle, &pathSlug,
			&chapterRowID, &chapterTitle, &chapterOrder); err != nil {
			return nil, nil, err
		}
		if chapterID == 0 {
			// 路径级（chapter_id=0 哨兵）
			pathRows = append(pathRows, pathRow{pathID: pathID, title: pathTitle, slug: pathSlug, note: note, sortOrder: sortOrder})
			continue
		}
		// 章节级：章节必须存在且已发布（pc.status=1），否则丢弃该行
		if !chapterRowID.Valid {
			continue
		}
		chapterRows = append(chapterRows, chapterRow{
			chapterID:  uint(chapterRowID.Int64),
			pathID:     pathID,
			pathTitle:  pathTitle,
			title:      chapterTitle.String,
			orderIndex: int(chapterOrder.Int64),
			note:       note,
			sortOrder:  sortOrder,
			relationID: relationID,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	sort.SliceStable(pathRows, func(i, j int) bool {
		if pathRows[i].sortOrder != pathRows[j].sortOrder {
			return pathRows[i].sortOrder < pathRows[j].sortOrder
		}
		return pathRows[i].pathID < pathRows[j].pathID
	})
	sort.SliceStable(chapterRows, func(i, j int) bool {
		if chapterRows[i].pathID != chapterRows[j].pathID {
			return chapterRows[i].pathID < chapterRows[j].pathID
		}
		if chapterRows[i].sortOrder != chapterRows[j].sortOrder {
			return chapterRows[i].sortOrder < chapterRows[j].sortOrder
		}
		return chapterRows[i].relationID < chapterRows[j].relationID
	})

	paths := make([]models.ToolRelatedPath, 0, len(pathRows))
	for _, p := range pathRows {
		paths = append(paths, models.ToolRelatedPath{ID: p.pathID, Title: p.title, Slug: p.slug, Note: p.note})
	}
	chapters := make([]models.ToolRelatedChapter, 0, len(chapterRows))
	for _, c := range chapterRows {
		chapters = append(chapters, models.ToolRelatedChapter{
			ID:         c.chapterID,
			PathID:     c.pathID,
			PathTitle:  c.pathTitle,
			Title:      c.title,
			OrderIndex: c.orderIndex,
			Note:       c.note,
		})
	}
	return paths, chapters, nil
}

// GetToolRelatedTools 详情 related_tools：只读 tool_relations，关联工具需在线（status=1 AND is_online=1 AND deleted_at IS NULL）。
// 严禁同分类回退。ORDER BY r.sort_order ASC, rt.id ASC。恒返回非 nil 切片。
func (r *ToolRepository) GetToolRelatedTools(toolID uint) ([]models.ToolRelatedTool, error) {
	query := "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? " +
		"ORDER BY r.sort_order ASC, rt.id ASC"

	rows, err := r.db.Query(query, toolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.ToolRelatedTool, 0)
	for rows.Next() {
		var item models.ToolRelatedTool
		if err := rows.Scan(&item.ID, &item.Name, &item.Slug, &item.Icon, &item.Description, &item.PricingModel, &item.RelationType, &item.Note); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// IsToolFavorited 登录用户是否收藏了该工具（favorites.type='tool'，target_id = tools.id 字符串）。
// userID 为空（匿名）不查库直接返回 false。
func (r *ToolRepository) IsToolFavorited(userID string, toolID uint) (bool, error) {
	if userID == "" {
		return false, nil
	}
	var one int
	err := r.db.QueryRow(
		"SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1",
		userID, strconv.FormatUint(uint64(toolID), 10),
	).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
