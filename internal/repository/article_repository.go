package repository

import (
	"context"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
)

// ArticleRepository 文章仓储
type ArticleRepository struct{}

// NewArticleRepository 创建文章仓储实例
func NewArticleRepository() *ArticleRepository {
	return &ArticleRepository{}
}

// GetList 获取文章列表(支持分页和分类筛选)
func (r *ArticleRepository) GetList(page, pageSize int, categoryCode string, keyword string) ([]models.Article, int64, error) {
	var articles []models.Article
	var total int64

	query := database.GetDB().Model(&models.Article{}).Where("articles.status = ?", 1)

	// 分类筛选 - 通过category_code关联查询
	if categoryCode != "" && categoryCode != "all" {
		query = query.Joins("JOIN categories ON articles.category_id = categories.id").
			Where("categories.code = ?", categoryCode)
	}

	// 关键词搜索 - 匹配标题和摘要
	if keyword != "" {
		searchPattern := "%" + keyword + "%"
		query = query.Where("articles.title LIKE ? OR articles.summary LIKE ?", searchPattern, searchPattern)
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (page - 1) * pageSize
	// 列表页只要徽章与职业影响，不要编辑按语正文与正文全文 ——
	// 一页 20 条就是 20 份要点 + 20 篇正文，响应体白白变大。
	//
	// ⚠ Select 必须加在 Count 之后：GORM 的 Count 会读 statement 的 Selects，
	//   若提前加且 Select 只剩一列，count 会变成 COUNT(那一列) 而非 count(*)
	//   （对可空列会少数）。先 Count 再 Select，count 永远是 count(*)。
	//   列表可能带 JOIN categories，所以列名要带 articles. 前缀避免歧义。
	query = query.Select(
		"articles.id",
		"articles.title",
		"articles.summary",
		"articles.original_url",
		"articles.source_id",
		"articles.category_id",
		"articles.author",
		"articles.published_at",
		"articles.status",
		"articles.created_at",
		"articles.access_level",
		"articles.translation_status",
		"articles.ai_directness",
		"articles.ai_relevance_score",
		"articles.ai_confidence",
		"articles.depth_level",
		"articles.depth_score",
		"articles.profession_impacts",
	)
	if err := query.Order("articles.published_at DESC").Offset(offset).Limit(pageSize).Find(&articles).Error; err != nil {
		return nil, 0, err
	}

	// 填充关联数据
	for i := range articles {
		r.fillArticleData(&articles[i])
	}

	return articles, total, nil
}

// GetByID 根据ID获取文章详情
func (r *ArticleRepository) GetByID(id uint) (*models.Article, error) {
	var article models.Article
	if err := database.GetDB().Where("id = ?", id).First(&article).Error; err != nil {
		return nil, err
	}

	// 填充关联数据
	r.fillArticleData(&article)

	return &article, nil
}

// GetCreatedBetween 获取「入库时间」落在 [start, end) 区间内的已发布文章。
//
// 为什么用 created_at 而不是 published_at：
//   - published_at 是**原文的发布时间**（采集器拿到什么就存什么，
//     见 internal/crawler/processor.go 的 PublishedAt 赋值处）。
//   - created_at 是**入库时间**，即「这篇文章什么时候进了我们的库」。
//   周报要的是「上周新增了哪些文章」——用 published_at 会出现两个错：
//     一篇上周的老文章本周被抓进来会被漏掉（入库在窗口内但原文时间是上周）；
//     一篇本周入库但原文标了上周时间的文章会在相邻两期重复出现。
//   所以窗口一律按 created_at 算，published_at 只用于展示。
//
// 只返回 status=1（已发布）的文章。
func (r *ArticleRepository) GetCreatedBetween(ctx context.Context, start, end time.Time, limit int) ([]models.Article, error) {
	var articles []models.Article

	query := database.GetDB().WithContext(ctx).
		Model(&models.Article{}).
		Where("status = ?", 1).
		Where("created_at >= ? AND created_at < ?", start, end).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&articles).Error
	if err != nil {
		return nil, err
	}

	for i := range articles {
		r.fillArticleData(&articles[i])
	}
	return articles, nil
}

// CountCreatedBetween 数「入库时间」落在 [start, end) 区间内的已发布文章。
//
// 每日汇总用它算「另有 X 篇未列出」—— 单封邮件只列前 N 篇，
// 但用户要知道昨天一共更新了多少篇。只数 status=1（已发布）的。
func (r *ArticleRepository) CountCreatedBetween(ctx context.Context, start, end time.Time) (int64, error) {
	var total int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.Article{}).
		Where("status = ?", 1).
		Where("created_at >= ? AND created_at < ?", start, end).
		Count(&total).Error
	if err != nil {
		return 0, err
	}
	return total, nil
}

// GetCategories 获取所有启用的文章分类
func (r *ArticleRepository) GetCategories() ([]models.Category, error) {
	var categories []models.Category
	if err := database.GetDB().Where("status = ?", 1).Order("sort_order ASC").Find(&categories).Error; err != nil {
		return nil, err
	}
	return categories, nil
}

// fillArticleData 填充文章的关联数据(来源名、分类名、标签、统计数据)
func (r *ArticleRepository) fillArticleData(article *models.Article) {
	db := database.GetDB()

	// 获取来源名称
	var source models.Source
	if err := db.Where("id = ?", article.SourceID).First(&source).Error; err == nil {
		article.SourceName = source.Name
	}

	// 获取分类名称
	var category models.Category
	if err := db.Where("id = ?", article.CategoryID).First(&category).Error; err == nil {
		article.CategoryName = category.Name
	}

	// 获取标签列表
	var relations []models.ArticleTagRelation
	if err := db.Where("article_id = ?", article.ID).Find(&relations).Error; err == nil {
		var tagIDs []uint
		for _, rel := range relations {
			tagIDs = append(tagIDs, rel.TagID)
		}

		if len(tagIDs) > 0 {
			var tags []models.Tag
			if err := db.Where("id IN ?", tagIDs).Find(&tags).Error; err == nil {
				for _, tag := range tags {
					article.Tags = append(article.Tags, tag.Name)
				}
			}
		}
	}

	// 获取统计数据
	var stats models.ArticleStats
	if err := db.Where("article_id = ?", article.ID).First(&stats).Error; err == nil {
		article.ViewCount = stats.ViewCount
		article.CommentCount = stats.CommentCount
		article.LikeCount = stats.LikeCount
	}
}

// IncrementViewCount 增加文章阅读量
func (r *ArticleRepository) IncrementViewCount(id uint) error {
	db := database.GetDB()

	// 先查找或创建统计记录
	var stats models.ArticleStats
	result := db.Where("article_id = ?", id).First(&stats)

	if result.Error != nil {
		// 不存在则创建
		stats = models.ArticleStats{
			ArticleID: id,
			ViewCount: 1,
		}
		return db.Create(&stats).Error
	}

	// 存在则更新
	return db.Model(&stats).Update("view_count", stats.ViewCount+1).Error
}

// GetCount 获取文章总数
func (r *ArticleRepository) GetCount() (int64, error) {
	var total int64
	if err := database.GetDB().Model(&models.Article{}).Where("articles.status = ?", "published").Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}
