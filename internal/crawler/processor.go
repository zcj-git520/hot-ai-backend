package crawler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hot-ai-backend/internal/models"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ProcessAndStoreArticle 处理并存储文章到数据库
// isRSS: 是否为 RSS 源，RSS 源跳过内容清洗和标题提取
func ProcessAndStoreArticle(ctx context.Context, article models.Article, db *gorm.DB, isRSS bool, aiClient *AIClient) error {
	logx.Infof("处理文章内容: %v (RSS: %v)", article.Title, isRSS)

	// 1. 检查必要字段
	if article.Content == "" {
		logx.Error("内容为空，跳过处理")
		return nil
	}

	// 2. 幂等检查：同一原文链接已入库则——
	//    译文完整（translation_status = ok）→ 直接跳过，省掉一次模型调用；
	//    译文不完整（unknown/partial/failed）→ 转补译分支。
	//    这一步在 AI 分析/翻译之前，所以译文欠账的文章以前永远补不上。
	if exists, err := articleExistsByURL(db, article.OriginalURL); err != nil {
		logx.Errorf("检查文章是否已存在失败: %v", err)
	} else if exists {
		if needsRetranslation(articleTranslationStatus(db, article.OriginalURL)) {
			logx.Infof("文章已存在但译文不完整，转补译: %s", article.OriginalURL)
			return retranslateArticle(ctx, article, db, aiClient)
		}
		logx.Infof("文章已存在，跳过入库: %s", article.OriginalURL)
		return nil
	}

	// 3. 处理内容（RSS 源跳过清洗）
	if !isRSS {
		// HTML 源需要清洗内容
		article.Content = cleanContent(article.Content)
		if article.Content == "" {
			logx.Error("清洗后内容为空，跳过处理")
			return nil
		}
	}
	if isWechatPlaceholder(article.Content) {
		article.Content = "当前微信文章抓取受反爬机制影响，无法获取正文，请查看原文查看"
	}

	// 3.5 语义去重：同一篇文章的不同 URL（追踪参数、镜像站）正文一样，指纹相同。
	//     放在 AI 分析之前，命中就省掉一次昂贵的模型调用。
	fingerprint := contentFingerprint(article.Content)
	if fingerprint != "" {
		exists, err := articleExistsByFingerprint(db, fingerprint)
		if err != nil {
			logx.Errorf("检查内容指纹失败: %v", err)
		} else if exists {
			logx.Infof("内容指纹重复（同一文章的不同 URL），跳过入库: %s", article.OriginalURL)
			return nil
		}
	}

	// 4. AI文章分析（优先进行，判断是否AI相关）
	var aiResult *AIArticleResponse
	// 候选工具清单（只含在线工具）：enrich 用它产出 related_tool_slugs，
	// 收到响应后也用同一份清单把 slug 映射成 tool_id 写 article_tool_relation。
	var enrichTools []ToolCandidate
	if aiClient != nil {
		// 把职业清单一起传给模型，模型才知道有哪些职业可选，
		// 也才可能输出「本文影响哪些职业、各自相关度」。
		professions, err := professionNamesForEnrich(db)
		if err != nil {
			// 查不到职业清单不该中断采集 —— 只是少一段职业影响而已。
			logx.Errorf("查职业清单失败: %v", err)
		}
		// 候选工具清单（slug/name/aliases，仅在线工具）；查不到同样不中断采集。
		var errTools error
		enrichTools, errTools = LoadOnlineToolsForEnrich(db)
		if errTools != nil {
			logx.Errorf("查工具清单失败: %v", errTools)
			enrichTools = nil
		}
		result, _, _ := aiClient.AnalyzeArticleAndSkip(
			ctx, article.Title, article.Content, professions, ToolCandidatesToAIToolRefs(enrichTools),
		)
		aiResult = result

		// 使用AI分析结果补充文章信息
		if aiResult != nil {
			article.CategoryID = getCategoryIDByName(aiResult.Category)
			if aiResult.Summary != "" {
				article.Summary = aiResult.Summary
			}
			// 审核产出落库（合并链带回来的新字段）
			article.AIDirectness = aiResult.AIDirectness
			article.AIRelevanceScore = aiResult.AIRelevanceScore
			article.AIConfidence = aiResult.Confidence
			article.DepthLevel = aiResult.DepthLevel
			article.DepthScore = aiResult.DepthScore
			// 编辑按语与职业影响
			applyAIEditorialFields(&article, aiResult)
		}
	}

	// 5. 仅对AI相关文章进行翻译
	if aiClient != nil && aiResult != nil {
		// 翻译前的正文：供应商拒答时会原样回显内容，那不是译文，
		// 得还原成原文，只用 translation_status 标记"译文不可用"。
		originalContent := article.Content

		titleOK, summaryOK, contentOK, err := aiClient.TranslateArticle(ctx, &article)
		if err != nil {
			logx.Errorf("翻译文章失败: %v", err)
		} else {
			logx.Infof("文章翻译成功")
		}
		// contentChinese 在翻译之后求值 —— 判的是"译文是不是中文"
		article.TranslationStatus = translationStatus(titleOK, summaryOK, contentOK, containsChinese(article.Content))
		if article.TranslationStatus == TranslationStatusBlocked {
			article.Content = originalContent
		}
	}

	// 6. 提取标签（从 article.Tags 切片和AI分析结果）
	var tags []string
	if len(article.Tags) > 0 {
		tags = make([]string, len(article.Tags))
		copy(tags, article.Tags)
	}
	// 合并AI分析提取的关键词作为标签
	if aiResult != nil && len(aiResult.Keywords) > 0 {
		tags = append(tags, aiResult.Keywords...)
	}

	// 7. 检查数据库连接
	if db == nil {
		logx.Error("数据库连接未初始化")
		return nil
	}

	// 8. 获取或创建来源
	sourceName := article.SourceName
	if sourceName == "" {
		sourceName = "未知来源"
	}
	sourceURL := sourceDomainFromURL(article.OriginalURL)
	source, err := createOrUpdateSource(db, sourceName, sourceURL)
	if err != nil {
		logx.Errorf("创建/更新来源失败: %v", err)
		return err
	}

	// 9. 准备文章数据
	now := time.Now()
	publishedAt := now
	if !article.PublishedAt.IsZero() {
		publishedAt = article.PublishedAt
	}

	// 设置文章字段（RSS 源跳过标题提取）
	if article.Title == "" && !isRSS {
		// HTML 源需要从内容中提取标题
		article.Title = extractTitle(article.Content)
		if article.Title == "" {
			article.Title = "未命名文章"
		}
	}
	// 如果AI分析没有返回摘要，使用内容前200字符
	if article.Summary == "" {
		article.Summary = truncateString(article.Content, 200)
	}
	article.SourceID = source.ID
	if article.CategoryID == 0 {
		article.CategoryID = 1 // 默认分类
	}
	if article.Author == "" {
		article.Author = "未知作者"
	}
	article.PublishedAt = publishedAt
	if article.Status == 0 {
		article.Status = 1 // 1-已发布
	}
	// 正文指纹在清洗后、AI 分析前算好（3.5），这里落库。
	// 用清洗后的原文算，不受翻译影响，保证同一篇文章不同 URL 指纹稳定。
	article.ContentFingerprint = fingerprint

	// 10. 创建文章（与「发布事件 outbox」在同一事务里）
	//
	// 为什么用 outbox 而不是在这里直接发信：
	//   - smtp.SendMail 是同步阻塞的（单封 0.5~3 秒），采集器是单 goroutine
	//     30 秒一轮，在入库路径里发信会把采集积压；
	//   - ProcessAndStoreArticle 的跳过路径与成功路径都返回 nil，
	//     调用方拿不到「本次新增了哪些文章」；
	//   - outbox 把「文章入库」与「发信」解耦：发信失败绝不影响文章入库，
	//     采集器重启也不丢事件（事件在库里）。
	//
	// 事务边界：文章行与 outbox 行一起提交 ——
	// 要么都成功（文章入库 + 事件待投递），要么都回滚。
	// 唯一键 uk_article_event(article_id, event_type) 保证同一篇文章只入队一次。
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&article).Error; err != nil {
			return err
		}
		// 只给「已发布」的文章写事件。采集器入库即 status=1（上面刚设的），
		// 但保留这层判断：万一将来有别的路径以 status=0 入库，
		// 不该给未发布的文章发推送。
		if article.Status != 1 {
			return nil
		}
		event := &models.ArticlePublishEvent{
			ArticleID: int64(article.ID),
			EventType: models.PushChannelNewContent,
			Status:    models.PublishEventStatusPending,
		}
		// DoNothing：撞上唯一键说明事件已存在（重复入库），忽略即可
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(event).Error
	}); err != nil {
		// 标题撞唯一键（uk_title）：同标题的连载文章已经入库过，
		// 后续每一期都会被挡掉 —— 这是正常跳过，不是采集故障。
		// 按信息级记录，别让采集器每天刷几千条 Error 1062，
		// 也别让一次「跳过」看起来像采集故障。
		if isDuplicateTitleKeyError(err) {
			logx.Infof("文章标题重复（唯一键 uk_title 冲突），跳过入库: %s", article.Title)
			return nil
		}
		// 并发场景下的兜底：唯一键冲突说明同一原文链接已被别的协程插入，静默跳过
		if isDuplicateURLKeyError(err) {
			logx.Infof("文章已存在（唯一键冲突），跳过入库: %s", article.OriginalURL)
			return nil
		}
		logx.Errorf("创建文章失败: %v", err)
		return err
	}

	// 11. 创建文章统计
	stats := &models.ArticleStats{
		ArticleID:    article.ID,
		ViewCount:    0,
		CommentCount: 0,
		LikeCount:    0,
	}
	db.Create(stats)

	// 12. 处理标签关联
	if len(tags) > 0 {
		processArticleTags(db, article.ID, tags)
	}

	// 13. 写 AI 产出的文章-工具关联（article_tool_relation, source='ai'）。
	//     放在文章已成功入库之后，且是 best-effort：写关联失败只记日志，
	//     不让它影响文章发布（不改返回值、不回滚文章）—— 关联缺了以后还能靠
	//     backfill-ai 兜底/重跑补上，文章丢了就没了。
	if aiResult != nil && len(aiResult.RelatedToolSlugs) > 0 {
		written, relErr := WriteAIArticleToolRelations(db, article.ID, aiResult.RelatedToolSlugs, enrichTools)
		if relErr != nil {
			logx.Errorf("写文章-工具关联失败（不影响文章发布, article_id=%d）: %v", article.ID, relErr)
		} else if written > 0 {
			logx.Infof("写入文章-工具关联 %d 条（article_id=%d）", written, article.ID)
		}
	}

	logx.Infof("文章存储成功: %s (ID: %d)", article.Title, article.ID)
	return nil
}

// retranslateArticle 补译一篇文章。
//
// 场景：文章当初入库时正文翻译失败（限速 429 或超时），标题已译成中文、
// 正文还是英文；之后每轮采集都被幂等检查挡住，永远补不上。
// 这里把已入库的原文取出来重新翻译，只更新译文相关的字段。
func retranslateArticle(ctx context.Context, article models.Article, db *gorm.DB, aiClient *AIClient) error {
	if aiClient == nil || db == nil {
		return nil
	}

	originalURL := strings.TrimSpace(article.OriginalURL)

	var existing models.Article
	if err := db.Where("original_url = ?", originalURL).First(&existing).Error; err != nil {
		logx.Errorf("补译时读取原文失败: %v", err)
		return err
	}

	// 已经是中文就不用再翻了 —— 但要把状态落成 ok，
	// 否则中文源的文章（量子位、雷峰网等）永远停在迁移 024 回填的 unknown，
	// 前台按状态显示「已译 / 未译」时会显示成"状态未知"。
	// 落成 ok 之后幂等分支直接跳过，这篇文章以后不会再有写库开销。
	if containsChinese(existing.Content) {
		if err := db.Model(&models.Article{}).
			Where("id = ?", existing.ID).
			Update("translation_status", TranslationStatusOK).Error; err != nil {
			logx.Errorf("更新译文状态失败: %v", err)
			return err
		}
		logx.Infof("原文已是中文，状态落成 ok: %s", originalURL)
		return nil
	}

	titleOK, summaryOK, contentOK, err := aiClient.TranslateArticle(ctx, &existing)
	if err != nil {
		logx.Errorf("补译失败: %v", err)
	}

	existing.TranslationStatus = translationStatus(titleOK, summaryOK, contentOK, containsChinese(existing.Content))

	// 只回写译文相关字段，且只写"确实译好了"的那几段 ——
	// 没译成功的那段保持原文，不能被空值覆盖掉。
	updates := map[string]interface{}{
		"translation_status": existing.TranslationStatus,
	}
	if titleOK && existing.Title != "" {
		updates["title"] = existing.Title
	}
	if summaryOK && existing.Summary != "" {
		updates["summary"] = existing.Summary
	}
	// 正文只有"确实是中文"才写回：供应商拒答时会把内容原样回显，
	// 写回去等于用回显内容覆盖原文（虽然多半一模一样，但没必要冒险）。
	if translationUsable(contentOK, existing.Content) {
		updates["content"] = existing.Content
	}

	if err := db.Model(&models.Article{}).
		Where("id = ?", existing.ID).
		Updates(updates).Error; err != nil {
		logx.Errorf("补译结果回写失败: %v", err)
		return err
	}

	logx.Infof("补译完成 [%s]: %s", existing.TranslationStatus, originalURL)
	return nil
}

// applyAIEditorialFields 把 AI 的编辑产出落到文章上。
//
// 编辑按语（key_points / ai_reason / keywords）与职业影响（profession_impacts）
// 是前台「编辑按语」和「与你岗位相关度」的数据来源 —— enrich 早就返回了这些字段，
// 但之前没落库，前台拿不到。
func applyAIEditorialFields(article *models.Article, aiResult *AIArticleResponse) {
	if article == nil || aiResult == nil {
		return
	}
	article.KeyPoints = models.JSONStringList(aiResult.KeyPoints)
	article.AIReason = aiResult.Reason
	article.Keywords = models.JSONStringList(aiResult.Keywords)
	if len(aiResult.ProfessionImpacts) > 0 {
		impacts := make(models.JSONPathList, 0, len(aiResult.ProfessionImpacts))
		for _, imp := range aiResult.ProfessionImpacts {
			impacts = append(impacts, map[string]interface{}{
				"profession": imp.Profession,
				"relevance":  imp.Relevance,
				"reason":     imp.Reason,
			})
		}
		article.ProfessionImpacts = impacts
	}
}

// professionNamesForEnrich 取职业名清单，交给 enrich 让模型顺带输出职业影响。
//
// 只取 name —— 模型只需要知道有哪些职业可选，不需要 id。
func professionNamesForEnrich(db *gorm.DB) ([]string, error) {
	if db == nil {
		return nil, nil
	}
	var names []string
	if err := db.Model(&models.Profession{}).
		Where("status = ?", 1).
		Order("sort_order ASC").
		Pluck("name", &names).Error; err != nil {
		return nil, err
	}
	return names, nil
}

// getCategoryIDByName 根据分类名称获取分类ID
func getCategoryIDByName(categoryName string) uint {
	categoryMap := map[string]uint{
		"动态": 1, // news - AI动态
		"学习": 3, // learn - 学习资源
		"工具": 4, // tool - 工具产品
		"职业": 2, // impact - 职业影响
	}
	if id, ok := categoryMap[categoryName]; ok {
		return id
	}
	return 1 // 默认返回"动态"
}

// cleanContent 清洗 HTML 内容
func cleanContent(content string) string {
	if content == "" {
		return ""
	}

	// 0. 检测微信文章占位符并替换
	if isWechatPlaceholder(content) {
		return "当前微信文章抓取受反爬机制影响，无法获取正文，请查看原文查看"
	}

	// 1. 解码 HTML 实体
	content = html.UnescapeString(content)

	// 2. 去除 HTML 标签
	reg := regexp.MustCompile(`<[^>]*>`)
	content = reg.ReplaceAllString(content, " ")

	// 3. 去除多余空白字符
	content = strings.Join(strings.Fields(content), " ")

	// 4. 去除首尾空白
	content = strings.TrimSpace(content)

	return content
}

// isWechatPlaceholder 检测微信文章占位符内容
func isWechatPlaceholder(content string) bool {
	// 检测常见的微信文章抓取失败占位符模式
	placeholderPatterns := []string{
		"视频 小程序 赞，轻点两下取消赞",
		"在看，轻点两下取消在看",
		"[图片]",
		"请点击此处输入图片说明",
		"当前文档由",
		"长按识别",
		"src=\"mmbiz",
		"data-src=\"mmbiz",
	}

	// 检测微信文章UI元素文本（残缺内容）
	wechatUIPatterns := []string{
		"赞，轻点两下取消赞",
		"在看，轻点两下取消在看",
		"轻点两下",
		"小程序",
	}
	wechatUICount := 0
	for _, pattern := range wechatUIPatterns {
		if strings.Contains(content, pattern) {
			wechatUICount++
		}
	}
	// 如果包含多个微信UI元素，基本可以判定为残缺内容
	if wechatUICount >= 2 {
		return true
	}

	for _, pattern := range placeholderPatterns {
		if strings.Contains(content, pattern) {
			return true
		}
	}

	// 检测是否包含典型的微信素材标识（如 mmbiz.qpic.cn）
	if strings.Contains(content, "mmbiz.qpic.cn") || strings.Contains(content, "mmbizurl") {
		return true
	}

	// 检测内容是否过短且包含"查看原文"等提示
	if strings.Contains(content, "查看原文") && len(content) < 200 {
		return true
	}

	return false
}

// extractTitle 从内容中提取标题
func extractTitle(content string) string {
	// 方法1: 查找 <title> 标签
	titleRegex := regexp.MustCompile(`<title>(.*?)</title>`)
	matches := titleRegex.FindStringSubmatch(content)
	if len(matches) > 1 {
		return strings.TrimSpace(matches[1])
	}

	// 方法2: 查找 H1 标签
	h1Regex := regexp.MustCompile(`<h1[^>]*>(.*?)</h1>`)
	matches = h1Regex.FindStringSubmatch(content)
	if len(matches) > 1 {
		return strings.TrimSpace(html.UnescapeString(matches[1]))
	}

	// 方法3: 查找 meta description
	metaRegex := regexp.MustCompile(`<meta[^>]*name=["']description["'][^>]*content=["'](.*?)["']`)
	matches = metaRegex.FindStringSubmatch(content)
	if len(matches) > 1 {
		return strings.TrimSpace(html.UnescapeString(matches[1]))
	}

	// 默认返回空
	return ""
}

// truncateString 截断字符串（按字符而非字节，避免UTF-8多字节字符被截断）
func truncateString(s string, maxLen int) string {
	if len([]rune(s)) <= maxLen {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLen]) + "..."
}

// createOrUpdateCategory 创建或更新分类
func createOrUpdateCategory(db *gorm.DB, categoryName string) (*models.Category, error) {
	var category models.Category
	err := db.Where("name = ?", categoryName).First(&category).Error

	if err == gorm.ErrRecordNotFound {
		// 创建新分类
		colors := []string{"#FF5733", "#33FF57", "#3357FF", "#F333FF", "#33FFF5", "#FFFF33", "#FF8C33", "#8C33FF"}
		categoryCounter := getAndUpdateCategoryCounter()
		category = models.Category{
			Name:      categoryName,
			Code:      strings.ToLower(strings.ReplaceAll(categoryName, " ", "_")),
			Color:     colors[categoryCounter%len(colors)],
			SortOrder: 0,
			Status:    1,
		}
		if err := db.Create(&category).Error; err != nil {
			return nil, err
		}
		logx.Infof("创建分类: %s", categoryName)
		return &category, nil
	} else if err != nil {
		return nil, err
	}

	return &category, nil
}

// categoryCounter 分类计数器
var categoryCounter int

// getAndUpdateCategoryCounter 获取并更新分类计数器
func getAndUpdateCategoryCounter() int {
	categoryCounter++
	return categoryCounter
}

// sourceDomainFromURL 从原文链接提取来源域名。
//
// 不能直接用整条链接当 domain：sources.domain 只有 varchar(200)，
// 长链接会插入失败；而且每篇文章都会新建一行来源，来源表会随文章数膨胀。
// 去掉 www. 前缀，与 sources 表里种子数据的域名写法保持一致（同一个站点只留一行来源）。
func sourceDomainFromURL(originalURL string) string {
	originalURL = strings.TrimSpace(originalURL)
	if originalURL == "" {
		return "unknown.com"
	}

	if parsed, err := url.Parse(originalURL); err == nil && parsed.Host != "" {
		host := parsed.Host
		if strings.HasPrefix(host, "www.") {
			host = strings.TrimPrefix(host, "www.")
		}
		return host
	}

	return "unknown.com"
}

// createOrUpdateSource 创建或更新来源
func createOrUpdateSource(db *gorm.DB, name, domain string) (*models.Source, error) {
	var source models.Source
	err := db.Where("domain = ?", domain).First(&source).Error

	if err == gorm.ErrRecordNotFound {
		// 创建新来源
		source = models.Source{
			Name:             name,
			Domain:           domain,
			LogoURL:          "",
			Description:      "",
			ReliabilityScore: 5,
			Status:           1,
		}
		if err := db.Create(&source).Error; err != nil {
			return nil, err
		}
		logx.Infof("创建来源: %s (%s)", name, domain)
		return &source, nil
	} else if err != nil {
		return nil, err
	}

	return &source, nil
}

// processArticleTags 处理文章标签关联
func processArticleTags(db *gorm.DB, articleID uint, tags []string) {
	// 标签名可能重复（article.Tags 与 AI 关键词会重叠），先去重，
	// 否则 article_tag_relation 主键 (article_id, tag_id) 会撞 1062 Duplicate entry
	seen := make(map[string]bool, len(tags))
	for _, tagName := range tags {
		tagName = strings.TrimSpace(tagName)
		if tagName == "" || seen[tagName] {
			continue
		}
		seen[tagName] = true

		// 获取或创建标签
		var tag models.Tag
		err := db.Where("name = ?", tagName).First(&tag).Error

		if err == gorm.ErrRecordNotFound {
			tag = models.Tag{
				Name:   tagName,
				Type:   0,
				Status: 1,
			}
			if err := db.Create(&tag).Error; err != nil {
				logx.Errorf("创建标签失败: %v", err)
				continue
			}
			logx.Infof("创建标签: %s", tagName)
		} else if err != nil {
			logx.Errorf("查询标签失败: %v", err)
			continue
		}

		// 创建文章标签关联（用 upsert，已存在则跳过）
		relation := models.ArticleTagRelation{
			ArticleID: articleID,
			TagID:     tag.ID,
		}

		if err := db.FirstOrCreate(&relation, relation).Error; err != nil {
			logx.Errorf("创建文章标签关联失败: %v", err)
		}
	}
}

// 译文状态
//
// 判定以"正文到底有没有译成中文"为准，不是"API 调用有没有成功"——
// 供应商对安全漏洞类内容会原样回显英文，调用是成功的但正文根本没译；
// 按调用成败算会把这种文章标成 ok，状态就成了假信息。
const (
	// TranslationStatusOK 正文已是可读的中文（原文即中文，或翻译成功）
	TranslationStatusOK = "ok"
	// TranslationStatusPartial 标题/摘要译好了，正文没译成中文（多为限速或超时，可重试）
	TranslationStatusPartial = "partial"
	// TranslationStatusFailed 连标题都没译成中文
	TranslationStatusFailed = "failed"
	// TranslationStatusBlocked 调用成功但结果仍是非中文
	// （供应商内容安全拒答、或原样回显英文）—— 重试无用，不该反复重试
	TranslationStatusBlocked = "blocked"
	// TranslationStatusUnknown 存量数据，状态未知（迁移 024 回填的值）
	TranslationStatusUnknown = "unknown"
)

var (
	// 去掉 HTML 标签，用于算指纹
	reHTMLTag = regexp.MustCompile(`(?s)<[^>]*>`)
	// 中日韩统一表意文字
	reCJK = regexp.MustCompile(`[\x{4e00}-\x{9fff}]`)
)

// contentFingerprint 计算正文的语义指纹。
//
// 目的是识别"同一篇文章的不同 URL"——带 UTM 追踪参数、镜像站、
// 同一篇文章被两个源同时收录时，original_url 不同但正文一样。
// 做法是去掉 HTML 标签与所有空白后取 sha256。
func contentFingerprint(content string) string {
	cleaned := reHTMLTag.ReplaceAllString(content, "")
	cleaned = strings.Join(strings.Fields(cleaned), "")
	if cleaned == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(cleaned))
	return hex.EncodeToString(sum[:])
}

// containsChinese 判断文本是否含中文。
// 用来判断"原文本来就是中文"（不需要翻译）还是"翻译后应是中文但没译成功"。
func containsChinese(text string) bool {
	return reCJK.MatchString(text)
}

// TranslationStatusOf 汇总译文状态（供 cmd/retranslate 等包外调用）。
//
// 包内的 translationStatus 是私有的，cmd/retranslate 是另一个包用不了；
// 这里包一层导出函数，免得把状态判定逻辑复制一份到命令里。
//
// contentChinese 必须由调用方在翻译**之后**求值（判的是译文是不是中文）。
func TranslationStatusOf(titleOK, summaryOK, contentOK, contentChinese bool) string {
	return translationStatus(titleOK, summaryOK, contentOK, contentChinese)
}

// ContainsChinese 判断文本是否含中文（供 cmd/retranslate 等包外调用）。
func ContainsChinese(text string) bool {
	return containsChinese(text)
}

// translationStatus 汇总译文状态。
//
// 判定以**正文是否已是中文**为准，而不是"API 调用是否成功"——
// 供应商对安全类内容会原样回显英文，调用是成功的但正文根本没译；
// 按调用成败算会把这种文章标成 ok，状态就成了假信息。
//
// 参数含义：
//
//	titleOK/summaryOK/contentOK —— 各段的翻译调用是否成功
//	contentChinese —— 翻译后正文是否已是中文（调用方在翻译之后求值）
//
// summaryOK 不参与判定：状态只描述"正文能不能读"，摘要没译好不影响这一条。
// 该参数保留是为了不动既有调用点（processor.go 的入库路径、cmd/retranslate）。
func translationStatus(titleOK, summaryOK, contentOK, contentChinese bool) string {
	if contentChinese {
		// 正文已是中文，内容可读
		return TranslationStatusOK
	}
	if !titleOK {
		// 标题都没译好，整篇不可用
		return TranslationStatusFailed
	}
	if contentOK {
		// 调用成功但正文仍是非中文 —— 供应商拒答或原样回显，重试无用
		return TranslationStatusBlocked
	}
	// 正文翻译调用失败（限速/超时），下一轮还能重试
	return TranslationStatusPartial
}

// translationUsable 判断一段"译文"能不能当作译文写回库。
//
// 调用成功 ≠ 译文可用：供应商对安全漏洞类内容会原样回显英文（或返回一句提示），
// 调用是成功的，但结果根本不是译文。这种内容不能写回库 —— 写回去会把英文原文
// 覆盖成供应商的回显，前台读到的正文就不是原文了。
//
// 译文得是中文才算可用（原文本来就是中文的情况，译文就是原文本身，也算数）。
func translationUsable(ok bool, text string) bool {
	return ok && strings.TrimSpace(text) != "" && containsChinese(text)
}
