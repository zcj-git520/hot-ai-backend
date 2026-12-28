-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 033：article_tool_relation（49 行，source='manual'）
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 027 新建 article_tool_relation（article_id BIGINT / tool_id BIGINT UNSIGNED / source ENUM('ai','manual')）
-- 数据来源: hotAI/seeds/article_tools.csv（49 行 / 38 篇不同文章 / 16 个工具）
--
-- 说明:
--   1) 派生表 v(article_id, tool_slug, score) JOIN articles a ON a.id=v.article_id JOIN tools t ON t.slug=v.tool_slug；
--      JOIN articles 保证无悬空文章 id：CSV 49 行，插入后应为 49 行；若不足 49 行说明有 article_id 在库里缺失
--      （或文章被删），需回报产品并核对。
--   2) 固定写入 source='manual'、created_at=NOW()；CSV 的 title / published_at / note 是核对列，不落库。
--   3) CSV 的 source 全为 manual（本文件显式写死 'manual'）；score 取 CSV 的 0-1 置信度。
--   4) INSERT IGNORE 靠唯一键 (article_id, tool_id) 幂等；重跑不新增行、不改已存在行（created_at 不变）。
--   5) 不按 articles.status 过滤（JOIN 仅校验 id 存在）；建议用下方注释 SQL 核对 38 篇均存在且 status=1。
--   6) 派生表字符串列显式 COLLATE utf8mb4_unicode_ci（配合 SET NAMES），避免与旧表 JOIN 的 collation 冲突。
--
-- 合并后校验见文件末尾 SELECT；回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 写入 49 条文章-工具关系（source='manual'；JOIN articles 保证无悬空）
-- ------------------------------------------------------------
INSERT IGNORE INTO `article_tool_relation` (`article_id`, `tool_id`, `source`, `score`, `created_at`)
SELECT a.id, t.id, 'manual', v.score, NOW()
FROM (
  SELECT
    30445 AS article_id,
    'claude' COLLATE utf8mb4_unicode_ci AS tool_slug,
    0.95 AS score
  UNION ALL
  SELECT 30496, 'claude', 0.95
  UNION ALL
  SELECT 30496, 'chatgpt', 0.90
  UNION ALL
  SELECT 30522, 'chatgpt', 0.90
  UNION ALL
  SELECT 30382, 'claude', 0.50
  UNION ALL
  SELECT 30369, 'claude', 0.90
  UNION ALL
  SELECT 30345, 'chatgpt', 0.50
  UNION ALL
  SELECT 30345, 'claude', 0.50
  UNION ALL
  SELECT 30136, 'claude', 0.60
  UNION ALL
  SELECT 30137, 'chatgpt', 0.50
  UNION ALL
  SELECT 30137, 'claude', 0.50
  UNION ALL
  SELECT 30102, 'microsoft-365', 0.40
  UNION ALL
  SELECT 30103, 'chatgpt', 0.80
  UNION ALL
  SELECT 30104, 'chatgpt', 0.40
  UNION ALL
  SELECT 30104, 'claude', 0.40
  UNION ALL
  SELECT 30258, 'chatgpt', 0.50
  UNION ALL
  SELECT 30258, 'claude', 0.50
  UNION ALL
  SELECT 4, 'midjourney', 0.95
  UNION ALL
  SELECT 24985, 'cursor', 0.90
  UNION ALL
  SELECT 22498, 'copilot', 0.90
  UNION ALL
  SELECT 22869, 'microsoft-365', 0.80
  UNION ALL
  SELECT 29307, 'chatgpt', 0.90
  UNION ALL
  SELECT 28746, 'chatgpt', 0.90
  UNION ALL
  SELECT 28309, 'chatgpt', 0.90
  UNION ALL
  SELECT 28021, 'chatgpt', 0.90
  UNION ALL
  SELECT 29996, 'claude', 0.90
  UNION ALL
  SELECT 30232, 'claude', 0.90
  UNION ALL
  SELECT 29976, 'claude', 0.90
  UNION ALL
  SELECT 29904, 'claude', 0.70
  UNION ALL
  SELECT 29904, 'chatgpt', 0.70
  UNION ALL
  SELECT 9, 'runway', 0.95
  UNION ALL
  SELECT 18065, 'suno', 0.90
  UNION ALL
  SELECT 17243, 'suno', 0.90
  UNION ALL
  SELECT 29424, 'notion-ai', 0.60
  UNION ALL
  SELECT 29163, 'cursor', 0.50
  UNION ALL
  SELECT 29163, 'copilot', 0.50
  UNION ALL
  SELECT 29163, 'codeium', 0.50
  UNION ALL
  SELECT 24978, 'elevenlabs', 0.40
  UNION ALL
  SELECT 27195, 'elevenlabs', 0.40
  UNION ALL
  SELECT 25731, 'dall-e-3', 0.40
  UNION ALL
  SELECT 25731, 'stable-diffusion', 0.40
  UNION ALL
  SELECT 17484, 'stable-diffusion', 0.40
  UNION ALL
  SELECT 17484, 'leonardo-ai', 0.40
  UNION ALL
  SELECT 29097, 'sora', 0.40
  UNION ALL
  SELECT 29097, 'runway', 0.40
  UNION ALL
  SELECT 21142, 'sora', 0.40
  UNION ALL
  SELECT 28314, 'pika', 0.40
  UNION ALL
  SELECT 30113, 'microsoft-365', 0.40
  UNION ALL
  SELECT 27724, 'microsoft-365', 0.40
) v
JOIN `articles` a ON a.id = v.article_id
JOIN `tools` t ON t.slug = v.tool_slug;

-- ------------------------------------------------------------
-- 2. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 49（不足 49：说明有 article_id 在库里不存在；找出缺失的 id 后回报产品）
SELECT 'article_tool_relation 种子行数(期望49)' AS metric, COUNT(*) AS value
  FROM `article_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.source = 'manual'
   AND r.article_id IN (30445, 30496, 30522, 30382, 30369, 30345, 30136, 30137, 30102, 30103, 30104, 30258, 4, 24985, 22498, 22869, 29307, 28746, 28309, 28021, 29996, 30232, 29976, 29904, 9, 18065, 17243, 29424, 29163, 24978, 27195, 25731, 17484, 29097, 21142, 28314, 30113, 27724)
   AND t.slug IN (
     'claude', 'chatgpt', 'microsoft-365', 'midjourney', 'cursor', 'copilot',
     'runway', 'suno', 'notion-ai', 'codeium', 'elevenlabs', 'dall-e-3',
     'stable-diffusion', 'leonardo-ai', 'sora', 'pika'
   );

-- 期望 38（CSV 中 38 篇不同文章在库里存在的数量）
SELECT 'CSV 中 38 个 article_id 在库里存在的数量(期望38)' AS metric, COUNT(*) AS value
  FROM `articles`
 WHERE `id` IN (30445, 30496, 30522, 30382, 30369, 30345, 30136, 30137, 30102, 30103, 30104, 30258, 4, 24985, 22498, 22869, 29307, 28746, 28309, 28021, 29996, 30232, 29976, 29904, 9, 18065, 17243, 29424, 29163, 24978, 27195, 25731, 17484, 29097, 21142, 28314, 30113, 27724);

-- 期望 0（悬空 article_id / tool_id）
SELECT '悬空 article_id 行数(期望0)' AS metric, COUNT(*) AS value
  FROM `article_tool_relation` r
  LEFT JOIN `articles` a ON a.id = r.article_id
 WHERE a.id IS NULL;
SELECT '悬空 tool_id 行数(期望0)' AS metric, COUNT(*) AS value
  FROM `article_tool_relation` r
  LEFT JOIN `tools` t ON t.id = r.tool_id
 WHERE t.id IS NULL;

-- 期望 16（16/19 工具命中）
SELECT '有相关资讯的种子工具数(期望16)' AS metric, COUNT(DISTINCT r.tool_id) AS value
  FROM `article_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.source = 'manual'
   AND t.slug IN (
     'claude', 'chatgpt', 'microsoft-365', 'midjourney', 'cursor', 'copilot',
     'runway', 'suno', 'notion-ai', 'codeium', 'elevenlabs', 'dall-e-3',
     'stable-diffusion', 'leonardo-ai', 'sora', 'pika'
   );

-- 核对 38 篇的 status / title / published_at（离线不可验，需在库核对；期望全部存在且 status=1）
-- SELECT `id`, `title`, `published_at`, `status` FROM `articles` WHERE `id` IN (30445, 30496, 30522, 30382, 30369, 30345, 30136, 30137, 30102, 30103, 30104, 30258, 4, 24985, 22498, 22869, 29307, 28746, 28309, 28021, 29996, 30232, 29976, 29904, 9, 18065, 17243, 29424, 29163, 24978, 27195, 25731, 17484, 29097, 21142, 28314, 30113, 27724) ORDER BY `id`;

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- DELETE r
--   FROM `article_tool_relation` r
--   JOIN `tools` t ON t.id = r.tool_id
--  WHERE r.source = 'manual'
--    AND r.article_id IN (30445, 30496, 30522, 30382, 30369, 30345, 30136, 30137, 30102, 30103, 30104, 30258, 4, 24985, 22498, 22869, 29307, 28746, 28309, 28021, 29996, 30232, 29976, 29904, 9, 18065, 17243, 29424, 29163, 24978, 27195, 25731, 17484, 29097, 21142, 28314, 30113, 27724)
--    AND t.slug IN (
--      'claude', 'chatgpt', 'microsoft-365', 'midjourney', 'cursor', 'copilot',
--      'runway', 'suno', 'notion-ai', 'codeium', 'elevenlabs', 'dall-e-3',
--      'stable-diffusion', 'leonardo-ai', 'sora', 'pika'
--    );
