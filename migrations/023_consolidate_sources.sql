-- ======================================================
-- AI 热点追踪平台 - 收敛来源表（sources.domain 污染修复）
-- 版本: v1.0
-- 日期: 2026-11-17
-- 背景: 采集模块把**整条原文链接**当成 sources.domain 写入（该列只有 varchar(200)），
--       结果每篇文章都新建一行来源，且长链接会直接插入失败。
--       生产实测 161 行来源里 155 行是整条 URL。
-- 本脚本: 按 host 归并来源行，把文章重新指向对应 host 的来源，再删掉没人引用的垃圾行。
--         文章的 source_name 显示不变（来源名沿用原来的）。
-- ======================================================

USE `hot_ai`;

-- ------------------------------------------------------------
-- 0. 清理前统计
-- ------------------------------------------------------------
SELECT '来源总行数' AS metric, COUNT(*) AS value FROM sources;
SELECT '域名是整条URL的行数' AS metric, COUNT(*) AS value
  FROM sources WHERE domain LIKE '%/%';

-- ------------------------------------------------------------
-- 1. 算出每篇文章所属的 host（去掉 www. 前缀，和种子数据的域名写法保持一致）
-- ------------------------------------------------------------
DROP TEMPORARY TABLE IF EXISTS tmp_article_host;
CREATE TEMPORARY TABLE tmp_article_host (
  article_id BIGINT NOT NULL PRIMARY KEY,
  domain VARCHAR(200) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO tmp_article_host (article_id, domain)
SELECT x.id,
       CASE WHEN x.h LIKE 'www.%' THEN SUBSTRING(x.h, 5) ELSE x.h END
  FROM (
    SELECT id,
           SUBSTRING_INDEX(SUBSTRING_INDEX(original_url, '://', -1), '/', 1) AS h
      FROM articles
     WHERE original_url IS NOT NULL
       AND original_url <> ''
  ) x;

-- ------------------------------------------------------------
-- 2. 每个 host 用哪个来源名（沿用该 host 下文章原本的来源名）
-- ------------------------------------------------------------
DROP TEMPORARY TABLE IF EXISTS tmp_host_name;
CREATE TEMPORARY TABLE tmp_host_name (
  domain VARCHAR(200) NOT NULL PRIMARY KEY,
  name VARCHAR(100) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO tmp_host_name (domain, name)
SELECT ah.domain, MIN(s.name)
  FROM tmp_article_host ah
  JOIN articles a ON a.id = ah.article_id
  JOIN sources s ON s.id = a.source_id
 GROUP BY ah.domain;

-- ------------------------------------------------------------
-- 3. 补齐缺失的 host 来源行（种子数据里已有的域名直接复用）
-- ------------------------------------------------------------
INSERT INTO sources (name, domain, logo_url, description, reliability_score, status, created_at, updated_at)
SELECT h.name, h.domain, '', '', 5, 1, NOW(), NOW()
  FROM tmp_host_name h
 WHERE NOT EXISTS (SELECT 1 FROM sources s WHERE s.domain = h.domain);

-- ------------------------------------------------------------
-- 4. 把文章重新指向对应 host 的来源行
-- ------------------------------------------------------------
UPDATE articles a
  JOIN tmp_article_host ah ON ah.article_id = a.id
  JOIN sources s
    ON s.domain = ah.domain
   AND s.id = (SELECT MIN(s2.id) FROM sources s2 WHERE s2.domain = ah.domain)
   SET a.source_id = s.id;

-- ------------------------------------------------------------
-- 5. 删掉不再被任何文章引用的来源行（每篇文章一行的那些垃圾）
-- ------------------------------------------------------------
DELETE FROM sources
 WHERE id NOT IN (SELECT DISTINCT source_id FROM articles WHERE source_id IS NOT NULL);

DROP TEMPORARY TABLE IF EXISTS tmp_article_host;
DROP TEMPORARY TABLE IF EXISTS tmp_host_name;

-- ------------------------------------------------------------
-- 6. 校验
-- ------------------------------------------------------------
SELECT '来源总行数' AS metric, COUNT(*) AS value FROM sources;
SELECT '域名是整条URL的行数' AS metric, COUNT(*) AS value
  FROM sources WHERE domain LIKE '%/%';
SELECT id, name, domain FROM sources ORDER BY id LIMIT 15;
SELECT COUNT(*) AS 引用了不存在的来源的文章数
  FROM articles a
  LEFT JOIN sources s ON s.id = a.source_id
 WHERE s.id IS NULL;
