-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 029：tool_tag_relations 按 tools.csv 重建（26 条）
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 无新表（tool_tag_relations / tool_tags 为 008b 已有表）；需先执行 028（新增 audio-gen / office 两个标签）
-- 数据来源: hotAI/seeds/tools.csv 的 tags 列（分号分隔 tool_tags.slug）
--
-- 说明:
--   1) 先按 19 个种子工具 slug 范围删除旧关系（009 的 19 条含 free/paid/chinese，CSV 已不用）；
--      只删 19 个 slug 范围内，不整表 DELETE，避免误删后台数据。
--   2) 再按 CSV 逐工具用 JOIN tool_tags ON tt.slug IN (...) 重建（tag id 由 slug 查）；
--      INSERT IGNORE 靠主键 (tool_id, tag_id) 幂等。合计 26 条、19/19 工具 >=1。
--   3) 旧 10 个 tool_tags 里的 free/paid/chinese 等行保留不删（只是不再有 relation 引用）。
--   4) 期望分布：llm 3 / chat 2 / writing 6 / image-gen 4 / coding 3 / video-gen 3 / open-source 1 / audio-gen 2 / office 2。
--   5) 字符串比较统一 utf8mb4_unicode_ci（SET NAMES；tools.slug / tool_tags.slug 列均为 utf8mb4_unicode_ci）。
--
-- 合并后校验见文件末尾 SELECT（期望: 26 行、19/19 工具有标签、分布一致）。
-- 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 删除旧关系（仅限 19 个种子工具 slug 范围，不整表删）
-- ------------------------------------------------------------
DELETE tr
FROM `tool_tag_relations` tr
JOIN `tools` t ON t.id = tr.tool_id
WHERE t.slug IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
);

-- ------------------------------------------------------------
-- 2. 按 tools.csv 重建 26 条标签关系（每个工具 1 条 INSERT，合计 26 个 (tool, tag) 对）
-- ------------------------------------------------------------
-- chatgpt: llm, chat, writing（3 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('llm', 'chat', 'writing')
WHERE t.slug = 'chatgpt';
-- claude: llm, chat, writing（3 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('llm', 'chat', 'writing')
WHERE t.slug = 'claude';
-- midjourney: image-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('image-gen')
WHERE t.slug = 'midjourney';
-- copilot: coding（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('coding')
WHERE t.slug = 'copilot';
-- cursor: coding（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('coding')
WHERE t.slug = 'cursor';
-- sora: video-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('video-gen')
WHERE t.slug = 'sora';
-- dall-e-3: image-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('image-gen')
WHERE t.slug = 'dall-e-3';
-- stable-diffusion: image-gen, open-source（2 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('image-gen', 'open-source')
WHERE t.slug = 'stable-diffusion';
-- runway: video-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('video-gen')
WHERE t.slug = 'runway';
-- suno: audio-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('audio-gen')
WHERE t.slug = 'suno';
-- leonardo-ai: image-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('image-gen')
WHERE t.slug = 'leonardo-ai';
-- notion-ai: writing, office（2 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('writing', 'office')
WHERE t.slug = 'notion-ai';
-- elevenlabs: audio-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('audio-gen')
WHERE t.slug = 'elevenlabs';
-- pika: video-gen（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('video-gen')
WHERE t.slug = 'pika';
-- jasper: writing（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('writing')
WHERE t.slug = 'jasper';
-- grammarly: writing（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('writing')
WHERE t.slug = 'grammarly';
-- copy-ai: writing（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('writing')
WHERE t.slug = 'copy-ai';
-- codeium: coding（1 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('coding')
WHERE t.slug = 'codeium';
-- microsoft-365: office, llm（2 条）
INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`)
SELECT t.id, tt.id
FROM `tools` t
JOIN `tool_tags` tt ON tt.slug IN ('office', 'llm')
WHERE t.slug = 'microsoft-365';

-- ------------------------------------------------------------
-- 3. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 26
SELECT '19 个种子工具的标签关系数(期望26)' AS metric, COUNT(*) AS value
  FROM `tool_tag_relations` tr
  JOIN `tools` t ON t.id = tr.tool_id
 WHERE t.slug IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
);

-- 期望 19（19/19 工具有标签）
SELECT '有标签的种子工具数(期望19)' AS metric, COUNT(DISTINCT tr.tool_id) AS value
  FROM `tool_tag_relations` tr
  JOIN `tools` t ON t.id = tr.tool_id
 WHERE t.slug IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
);

-- 期望：llm 3 / chat 2 / writing 6 / image-gen 4 / coding 3 / video-gen 3 / open-source 1 / audio-gen 2 / office 2
SELECT tt.`slug` AS tag_slug, COUNT(*) AS tool_count
  FROM `tool_tag_relations` tr
  JOIN `tools` t ON t.id = tr.tool_id
  JOIN `tool_tags` tt ON tt.id = tr.tag_id
 WHERE t.slug IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
 GROUP BY tt.`slug`
 ORDER BY tool_count DESC, tt.`slug`;

-- 期望 0（没有引用旧 free/paid/chinese 的关系）
SELECT '种子工具引用旧标签(free/paid/chinese)的关系数(期望0)' AS metric, COUNT(*) AS value
  FROM `tool_tag_relations` tr
  JOIN `tools` t ON t.id = tr.tool_id
  JOIN `tool_tags` tt ON tt.id = tr.tag_id
 WHERE t.slug IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
   AND tt.slug IN ('free', 'paid', 'chinese');

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- 1) 删除本次重建的 26 条（限 19 个种子工具 × 本批用到的 9 个 tag slug）
-- DELETE tr
--   FROM `tool_tag_relations` tr
--   JOIN `tools` t ON t.id = tr.tool_id
--   JOIN `tool_tags` tt ON tt.id = tr.tag_id
--  WHERE t.slug IN (
--   'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
--   'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
--   'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
--   'microsoft-365'
-- )
--    AND tt.slug IN ('llm', 'chat', 'writing', 'image-gen', 'coding', 'video-gen', 'open-source', 'audio-gen', 'office');
-- 2) 还原 009_seed_tools_data.sql 的 19 条旧关系（旧种子的 tool id 1/2/7/8/16；tag id 1..10）
-- INSERT IGNORE INTO `tool_tag_relations` (`tool_id`, `tag_id`) VALUES
--   (1, 1), (1, 2), (1, 3), (1, 7), (1, 10),      -- chatgpt
--   (2, 1), (2, 2), (2, 3), (2, 7), (2, 10),      -- claude
--   (7, 4), (7, 8), (7, 9),                       -- midjourney
--   (8, 4), (8, 7), (8, 9),                       -- stable-diffusion
--   (16, 6), (16, 7), (16, 9);                    -- copilot
