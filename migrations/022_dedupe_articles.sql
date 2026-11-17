-- ======================================================
-- AI 热点追踪平台 - 文章去重 + original_url 唯一索引
-- 版本: v1.0
-- 日期: 2026-11-17
-- 背景: 抓取器每轮都会把同一篇文章重新入库（Miniflux 已读条目仍被再次拉取，
--       入库前又没有幂等检查），生产环境实测同一 URL 一天被插入 21 次，
--       抽样 500 条文章中 409 条是重复的。
-- 本脚本: 1) 清理重复文章 2) 给 original_url 加唯一索引，从数据库层兜底
-- ======================================================

USE `hot_ai`;

-- ------------------------------------------------------------
-- 0. 清理前先看一眼规模
-- ------------------------------------------------------------
SELECT '迁移前文章总数' AS metric, COUNT(*) AS value FROM articles;
SELECT '迁移前重复URL数' AS metric, COUNT(*) AS value
  FROM (SELECT original_url FROM articles
         WHERE original_url IS NOT NULL AND original_url <> ''
         GROUP BY original_url HAVING COUNT(*) > 1) t;

-- ------------------------------------------------------------
-- 1. 空串转 NULL
--    MySQL 唯一索引把 NULL 视为互不相同，多行 NULL 不会冲突；
--    而空串 '' 只能存在一行，不转换会导致唯一索引建不上。
-- ------------------------------------------------------------
UPDATE articles SET original_url = NULL WHERE original_url = '';

-- ------------------------------------------------------------
-- 2. 删除重复文章
--    每个 original_url 只保留一条，保留优先级:
--      已发布(status=1) > 待审核 > 已删除
--      正文更长 > 标题更长 > id 更小
--    article_stats / article_tag_relation 有 ON DELETE CASCADE，会自动清理
-- ------------------------------------------------------------
DROP TEMPORARY TABLE IF EXISTS tmp_article_keep;
CREATE TEMPORARY TABLE tmp_article_keep (
  id BIGINT NOT NULL PRIMARY KEY
);

INSERT INTO tmp_article_keep (id)
SELECT a.id
  FROM articles a
  LEFT JOIN articles b
    ON b.original_url = a.original_url
   AND (
        (b.status = 1) > (a.status = 1)
     OR ((b.status = 1) = (a.status = 1)
         AND (
              CHAR_LENGTH(COALESCE(b.content, '')) > CHAR_LENGTH(COALESCE(a.content, ''))
           OR (CHAR_LENGTH(COALESCE(b.content, '')) = CHAR_LENGTH(COALESCE(a.content, ''))
           AND CHAR_LENGTH(COALESCE(b.title, '')) > CHAR_LENGTH(COALESCE(a.title, '')))
           OR (CHAR_LENGTH(COALESCE(b.content, '')) = CHAR_LENGTH(COALESCE(a.content, ''))
           AND CHAR_LENGTH(COALESCE(b.title, '')) = CHAR_LENGTH(COALESCE(a.title, ''))
           AND b.id < a.id)
         ))
       )
 WHERE a.original_url IS NOT NULL
   AND a.original_url <> ''
   AND b.id IS NULL;

DELETE FROM articles
 WHERE original_url IS NOT NULL
   AND original_url <> ''
   AND id NOT IN (SELECT id FROM tmp_article_keep);

DROP TEMPORARY TABLE IF EXISTS tmp_article_keep;

-- ------------------------------------------------------------
-- 3. original_url 唯一索引（数据库层兜底，代码里也有幂等检查）
--    用 255 字符前缀索引：utf8mb4 下 255*4=1020 字节，
--    兼容 InnoDB COMPACT 行格式的 767 字节限制。
-- ------------------------------------------------------------
SET @idx_exists := (
  SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE()
     AND TABLE_NAME = 'articles'
     AND INDEX_NAME = 'uk_article_original_url'
);

SET @ddl := IF(@idx_exists = 0,
  'ALTER TABLE `articles` ADD UNIQUE KEY `uk_article_original_url` (`original_url`(255))',
  'DO 0');

PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- ------------------------------------------------------------
-- 4. 校验
-- ------------------------------------------------------------
SELECT '迁移后文章总数' AS metric, COUNT(*) AS value FROM articles;
SELECT '迁移后重复URL数' AS metric, COUNT(*) AS value
  FROM (SELECT original_url FROM articles
         WHERE original_url IS NOT NULL AND original_url <> ''
         GROUP BY original_url HAVING COUNT(*) > 1) t;
SHOW INDEX FROM articles WHERE Key_name = 'uk_article_original_url';
