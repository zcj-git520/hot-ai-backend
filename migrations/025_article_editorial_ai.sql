-- ======================================================
-- AI 热点追踪平台 - 文章编辑按语与职业影响
-- 版本: v1.0
-- 背景：
--   采集器的 enrich 响应里本来就带 key_points / reason / keywords，
--   但一直没有落库，前台拿不到 → 「编辑按语」无从展示。
--   profession_impacts 是本次新增的概念：本文影响哪些职业、各自相关度多少。
--   它让「与你岗位相关度」不需要另建匹配表，也不需要额外一次模型调用 ——
--   合并链在同一次调用里顺带输出。
-- 注意：MariaDB 的 JSON 是 LONGTEXT 的别名（GORM tag 写 type:json）。
-- ======================================================

USE `hot_ai`;

ALTER TABLE articles
  ADD COLUMN IF NOT EXISTS `key_points` JSON NULL COMMENT 'AI 编辑按语要点（最多 3 条）' AFTER `ai_confidence`,
  ADD COLUMN IF NOT EXISTS `ai_reason` VARCHAR(500) NOT NULL DEFAULT '' COMMENT 'AI 判断理由' AFTER `key_points`,
  ADD COLUMN IF NOT EXISTS `keywords` JSON NULL COMMENT 'AI 提取的关键词' AFTER `ai_reason`,
  ADD COLUMN IF NOT EXISTS `profession_impacts` JSON NULL COMMENT '本文影响的职业与相关度 [{profession,relevance,reason}]' AFTER `keywords`;

-- 存量文章标记为「无 AI 产出」，便于补跑命令扫描
UPDATE articles SET `ai_reason` = '' WHERE `ai_reason` IS NULL;

-- 校验
SELECT COUNT(*) AS articles_total FROM articles;
SHOW COLUMNS FROM articles WHERE Field IN ('key_points', 'ai_reason', 'keywords', 'profession_impacts');
