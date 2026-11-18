-- ======================================================
-- AI 热点追踪平台 - 文章 AI 产出与采集状态
-- 版本: v1.0
-- 日期: 2026-11-17
-- 背景：
--   1) 合并链 article_enrich 现在一次调用产出审核+摘要+分类，其中
--      ai_directness / ai_relevance_score / depth_level / depth_score /
--      ai_confidence 这几项没有列可放；
--   2) 采集器的幂等检查在翻译之前，译文缺失的文章被永久挡住
--      （线上 199 篇里 27 篇正文仍是纯英文），需要 translation_status
--      来区分"已译好"和"没译好"；
--   3) 去重目前只认 original_url，同一篇文章的不同 URL（带追踪参数、
--      镜像站）仍会重复入库，需要内容级指纹。
-- ======================================================

USE `hot_ai`;

ALTER TABLE `articles`
  ADD COLUMN IF NOT EXISTS `ai_directness` VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'AI相关度: direct/indirect/unrelated' AFTER `access_level`,
  ADD COLUMN IF NOT EXISTS `ai_relevance_score` FLOAT NOT NULL DEFAULT 0 COMMENT 'AI相关性评分 0-1' AFTER `ai_directness`,
  ADD COLUMN IF NOT EXISTS `ai_confidence` FLOAT NOT NULL DEFAULT 0 COMMENT '分类置信度 0-1' AFTER `ai_relevance_score`,
  ADD COLUMN IF NOT EXISTS `depth_level` VARCHAR(16) NOT NULL DEFAULT '' COMMENT '内容深度: surface/technical/research' AFTER `ai_confidence`,
  ADD COLUMN IF NOT EXISTS `depth_score` FLOAT NOT NULL DEFAULT 0 COMMENT '深度评分 0-1' AFTER `depth_level`,
  ADD COLUMN IF NOT EXISTS `translation_status` VARCHAR(16) NOT NULL DEFAULT '' COMMENT '译文状态: ok/partial/failed/blocked/unknown' AFTER `depth_score`,
  ADD COLUMN IF NOT EXISTS `content_fingerprint` CHAR(64) DEFAULT NULL COMMENT '正文归一化 sha256，用于语义去重' AFTER `translation_status`;

-- 语义去重：同一篇文章的不同 URL 会命中同一个指纹
SET @idx_exists := (
  SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE()
     AND TABLE_NAME = 'articles'
     AND INDEX_NAME = 'idx_articles_fingerprint'
);

SET @ddl := IF(@idx_exists = 0,
  'ALTER TABLE `articles` ADD INDEX `idx_articles_fingerprint` (`content_fingerprint`)',
  'DO 0');

PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- 存量文章先标成 unknown，采集器后续遇到同 URL 时会判断并补译
UPDATE `articles` SET `translation_status` = 'unknown'
 WHERE `translation_status` = '' AND `original_url` IS NOT NULL AND `original_url` <> '';

-- 校验
SELECT COUNT(*) AS articles_total FROM articles;
SELECT translation_status, COUNT(*) AS n FROM articles GROUP BY translation_status;
SHOW INDEX FROM articles WHERE Key_name = 'idx_articles_fingerprint';
