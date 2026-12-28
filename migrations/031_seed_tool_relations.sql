-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 031：tool_relations（68 行 = 34 对双向）
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 027 新建 tool_relations（tool_id / related_tool_id BIGINT UNSIGNED，唯一键 (tool_id, related_tool_id)）
-- 数据来源: hotAI/seeds/tool_relations.csv（最终版：34 对双向各一行，note 均为中性双向句）
--
-- 说明:
--   1) 派生表 v(tool_slug, related_tool_slug, relation_type, note, sort_order) JOIN tools t1/t2 取 id。
--   2) 最终 CSV 每个无序对已双向各写一行，直接 INSERT IGNORE 即可；唯一键 (tool_id, related_tool_id) 幂等。
--      与「后台 PUT 整体替换 + 自动写反向行」不冲突。
--   3) relation_type 枚举: alternative / complement / related；无自引用、无悬空 slug。
--   4) 期望 68 行、19/19 工具至少 2 条关联；relation_type 分布 alternative 32 / complement 34 / related 2。
--   5) 派生表字符串列显式 COLLATE utf8mb4_unicode_ci（配合 SET NAMES），避免与旧表 JOIN 的 collation 冲突。
--
-- 合并后校验见文件末尾 SELECT（期望: 68 行、对称缺反向 0 行、无自环）。
-- 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 写入 68 条工具关联（derived table JOIN tools t1/t2 取 id）
-- ------------------------------------------------------------
INSERT IGNORE INTO `tool_relations` (`tool_id`, `related_tool_id`, `relation_type`, `note`, `sort_order`)
SELECT t1.id, t2.id, v.relation_type, v.note, v.sort_order
FROM (
  SELECT
    'midjourney' COLLATE utf8mb4_unicode_ci AS tool_slug,
    'dall-e-3' COLLATE utf8mb4_unicode_ci AS related_tool_slug,
    'alternative' COLLATE utf8mb4_unicode_ci AS relation_type,
    '同类图像生成工具：Midjourney 艺术风格更强，DALL·E 3 更易上手、直接用自然语言出图' COLLATE utf8mb4_unicode_ci AS note,
    1 AS sort_order
  UNION ALL
  SELECT 'dall-e-3', 'midjourney', 'alternative', '同类图像生成工具：Midjourney 艺术风格更强，DALL·E 3 更易上手、直接用自然语言出图', 1
  UNION ALL
  SELECT 'midjourney', 'leonardo-ai', 'alternative', '同类图像生成工具：Midjourney 风格化更强，Leonardo AI 免费额度更足', 2
  UNION ALL
  SELECT 'leonardo-ai', 'midjourney', 'alternative', '同类图像生成工具：Midjourney 风格化更强，Leonardo AI 免费额度更足', 1
  UNION ALL
  SELECT 'midjourney', 'stable-diffusion', 'alternative', '同类图像生成工具：Midjourney 云端开箱即用，Stable Diffusion 开源可本地部署定制', 3
  UNION ALL
  SELECT 'stable-diffusion', 'midjourney', 'alternative', '同类图像生成工具：Midjourney 云端开箱即用，Stable Diffusion 开源可本地部署定制', 1
  UNION ALL
  SELECT 'dall-e-3', 'leonardo-ai', 'alternative', '同类图像生成工具：DALL·E 3 指令理解强，Leonardo AI 免费额度更足、社区模型丰富', 2
  UNION ALL
  SELECT 'leonardo-ai', 'dall-e-3', 'alternative', '同类图像生成工具：DALL·E 3 指令理解强，Leonardo AI 免费额度更足、社区模型丰富', 2
  UNION ALL
  SELECT 'chatgpt', 'claude', 'alternative', '两大通用大模型：ChatGPT 综合均衡，Claude 擅长长文本与写作', 1
  UNION ALL
  SELECT 'claude', 'chatgpt', 'alternative', '两大通用大模型：ChatGPT 综合均衡，Claude 擅长长文本与写作', 1
  UNION ALL
  SELECT 'chatgpt', 'microsoft-365', 'alternative', '都面向日常办公写作：ChatGPT 通用对话，Microsoft 365 Copilot 直接集成在 Office 里', 2
  UNION ALL
  SELECT 'microsoft-365', 'chatgpt', 'alternative', '都面向日常办公写作：ChatGPT 通用对话，Microsoft 365 Copilot 直接集成在 Office 里', 1
  UNION ALL
  SELECT 'notion-ai', 'microsoft-365', 'alternative', '同样面向办公文档的 AI 助手：Notion AI 偏知识库 / 笔记，Microsoft 365 Copilot 偏 Word / Excel / PPT', 1
  UNION ALL
  SELECT 'microsoft-365', 'notion-ai', 'alternative', '同样面向办公文档的 AI 助手：Notion AI 偏知识库 / 笔记，Microsoft 365 Copilot 偏 Word / Excel / PPT', 2
  UNION ALL
  SELECT 'cursor', 'copilot', 'alternative', '同为 AI 编程辅助：Cursor 走编辑器 + 代码库问答，Copilot 深度集成 GitHub / IDE', 1
  UNION ALL
  SELECT 'copilot', 'cursor', 'alternative', '同为 AI 编程辅助：Cursor 走编辑器 + 代码库问答，Copilot 深度集成 GitHub / IDE', 1
  UNION ALL
  SELECT 'cursor', 'codeium', 'alternative', '同类 AI 编程助手：Cursor 功能更全，Codeium 个人版完全免费', 2
  UNION ALL
  SELECT 'codeium', 'cursor', 'alternative', '同类 AI 编程助手：Cursor 功能更全，Codeium 个人版完全免费', 1
  UNION ALL
  SELECT 'copilot', 'codeium', 'alternative', '同类 AI 编程助手：GitHub Copilot 与 GitHub 深度集成，Codeium 免费、支持 70+ 语言', 2
  UNION ALL
  SELECT 'codeium', 'copilot', 'alternative', '同类 AI 编程助手：GitHub Copilot 与 GitHub 深度集成，Codeium 免费、支持 70+ 语言', 2
  UNION ALL
  SELECT 'sora', 'runway', 'alternative', '同类 AI 视频工具：Sora 生成质量突出，Runway 编辑与特效功能更全', 1
  UNION ALL
  SELECT 'runway', 'sora', 'alternative', '同类 AI 视频工具：Sora 生成质量突出，Runway 编辑与特效功能更全', 1
  UNION ALL
  SELECT 'sora', 'pika', 'alternative', '同类 AI 视频工具：Sora 偏高质量长镜头，Pika 轻量、上手更快', 2
  UNION ALL
  SELECT 'pika', 'sora', 'alternative', '同类 AI 视频工具：Sora 偏高质量长镜头，Pika 轻量、上手更快', 1
  UNION ALL
  SELECT 'runway', 'pika', 'alternative', '同类 AI 视频工具：Runway 功能全面，Pika 更轻量、上手更快', 2
  UNION ALL
  SELECT 'pika', 'runway', 'alternative', '同类 AI 视频工具：Runway 功能全面，Pika 更轻量、上手更快', 2
  UNION ALL
  SELECT 'jasper', 'copy-ai', 'alternative', '同为营销文案工具：Jasper 模板与品牌语气更强，Copy.ai 批量产出更快', 1
  UNION ALL
  SELECT 'copy-ai', 'jasper', 'alternative', '同为营销文案工具：Jasper 模板与品牌语气更强，Copy.ai 批量产出更快', 1
  UNION ALL
  SELECT 'jasper', 'chatgpt', 'alternative', '营销文案写作：Jasper 模板化专精，ChatGPT 通用灵活', 2
  UNION ALL
  SELECT 'chatgpt', 'jasper', 'alternative', '营销文案写作：Jasper 模板化专精，ChatGPT 通用灵活', 3
  UNION ALL
  SELECT 'copy-ai', 'chatgpt', 'alternative', '文案写作：Copy.ai 模板化批量出稿，ChatGPT 通用灵活', 2
  UNION ALL
  SELECT 'chatgpt', 'copy-ai', 'alternative', '文案写作：Copy.ai 模板化批量出稿，ChatGPT 通用灵活', 4
  UNION ALL
  SELECT 'midjourney', 'runway', 'complement', '出图后直接生成动态视频', 4
  UNION ALL
  SELECT 'runway', 'midjourney', 'complement', '出图后直接生成动态视频', 3
  UNION ALL
  SELECT 'midjourney', 'pika', 'complement', '静态出图 + 轻量动态镜头', 5
  UNION ALL
  SELECT 'pika', 'midjourney', 'complement', '静态出图 + 轻量动态镜头', 3
  UNION ALL
  SELECT 'dall-e-3', 'chatgpt', 'complement', '在 ChatGPT 里直接用自然语言出图', 3
  UNION ALL
  SELECT 'chatgpt', 'dall-e-3', 'complement', '在 ChatGPT 里直接用自然语言出图', 5
  UNION ALL
  SELECT 'stable-diffusion', 'runway', 'complement', '本地出图后用 Runway 做动态', 2
  UNION ALL
  SELECT 'runway', 'stable-diffusion', 'complement', '本地出图后用 Runway 做动态', 4
  UNION ALL
  SELECT 'chatgpt', 'notion-ai', 'complement', '把对话结果沉淀成文档', 6
  UNION ALL
  SELECT 'notion-ai', 'chatgpt', 'complement', '把对话结果沉淀成文档', 2
  UNION ALL
  SELECT 'chatgpt', 'cursor', 'complement', '写代码时切到专用编辑器', 7
  UNION ALL
  SELECT 'cursor', 'chatgpt', 'complement', '写代码时切到专用编辑器', 3
  UNION ALL
  SELECT 'chatgpt', 'grammarly', 'complement', '英文写作后润色', 8
  UNION ALL
  SELECT 'grammarly', 'chatgpt', 'complement', '英文写作后润色', 1
  UNION ALL
  SELECT 'claude', 'cursor', 'complement', '在 IDE 里直接调用大模型', 2
  UNION ALL
  SELECT 'cursor', 'claude', 'complement', '在 IDE 里直接调用大模型', 4
  UNION ALL
  SELECT 'claude', 'notion-ai', 'complement', '长文产出后沉淀进知识库', 3
  UNION ALL
  SELECT 'notion-ai', 'claude', 'complement', '长文产出后沉淀进知识库', 3
  UNION ALL
  SELECT 'sora', 'dall-e-3', 'complement', '先用图像定风格，再生成视频', 3
  UNION ALL
  SELECT 'dall-e-3', 'sora', 'complement', '先用图像定风格，再生成视频', 4
  UNION ALL
  SELECT 'sora', 'suno', 'complement', '给生成的视频配乐', 4
  UNION ALL
  SELECT 'suno', 'sora', 'complement', '给生成的视频配乐', 1
  UNION ALL
  SELECT 'suno', 'elevenlabs', 'complement', '一个写歌，一个配音', 2
  UNION ALL
  SELECT 'elevenlabs', 'suno', 'complement', '一个写歌，一个配音', 1
  UNION ALL
  SELECT 'suno', 'chatgpt', 'complement', '先写歌词再谱曲', 3
  UNION ALL
  SELECT 'chatgpt', 'suno', 'complement', '先写歌词再谱曲', 9
  UNION ALL
  SELECT 'elevenlabs', 'chatgpt', 'complement', '先写旁白稿再配音', 2
  UNION ALL
  SELECT 'chatgpt', 'elevenlabs', 'complement', '先写旁白稿再配音', 10
  UNION ALL
  SELECT 'jasper', 'grammarly', 'complement', '英文文案产出后润色', 3
  UNION ALL
  SELECT 'grammarly', 'jasper', 'complement', '英文文案产出后润色', 2
  UNION ALL
  SELECT 'copy-ai', 'grammarly', 'complement', '文案产出后润色', 3
  UNION ALL
  SELECT 'grammarly', 'copy-ai', 'complement', '文案产出后润色', 3
  UNION ALL
  SELECT 'copilot', 'chatgpt', 'complement', '遇到报错 / 方案问题用通用助手讨论', 3
  UNION ALL
  SELECT 'chatgpt', 'copilot', 'complement', '遇到报错 / 方案问题用通用助手讨论', 11
  UNION ALL
  SELECT 'copilot', 'microsoft-365', 'related', '同名不同用途：GitHub Copilot 面向代码，Microsoft 365 Copilot 面向办公', 4
  UNION ALL
  SELECT 'microsoft-365', 'copilot', 'related', '同名不同用途：GitHub Copilot 面向代码，Microsoft 365 Copilot 面向办公', 3
) v
JOIN `tools` t1 ON t1.slug = v.tool_slug
JOIN `tools` t2 ON t2.slug = v.related_tool_slug;

-- ------------------------------------------------------------
-- 2. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 68
SELECT '19 个种子工具之间的 tool_relations 行数(期望68)' AS metric, COUNT(*) AS value
  FROM `tool_relations` r
  JOIN `tools` t1 ON t1.id = r.tool_id
  JOIN `tools` t2 ON t2.id = r.related_tool_id
 WHERE t1.slug IN (
     'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
     'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
     'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
     'microsoft-365'
   )
   AND t2.slug IN (
     'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
     'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
     'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
     'microsoft-365'
   );

-- 期望 0（A->B 存在但 B->A 缺失的行；CSV 已严格对称）
SELECT '缺反向行的关联数(期望0)' AS metric, COUNT(*) AS value
  FROM `tool_relations` r1
  LEFT JOIN `tool_relations` r2
         ON r2.tool_id = r1.related_tool_id
        AND r2.related_tool_id = r1.tool_id
 WHERE r2.id IS NULL;

-- 期望 0（自引用）
SELECT '自引用行数(期望0)' AS metric, COUNT(*) AS value
  FROM `tool_relations`
 WHERE `tool_id` = `related_tool_id`;

-- 期望：alternative 32 / complement 34 / related 2
SELECT `relation_type`, COUNT(*) AS row_count
  FROM `tool_relations`
 GROUP BY `relation_type`
 ORDER BY `relation_type`;

-- 期望 19（19/19 工具都有相关工具）
SELECT '有关联工具的种子工具数(期望19)' AS metric, COUNT(DISTINCT r.tool_id) AS value
  FROM `tool_relations` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE t.slug IN (
     'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
     'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
     'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
     'microsoft-365'
   );

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- DELETE r
--   FROM `tool_relations` r
--   JOIN `tools` t1 ON t1.id = r.tool_id
--   JOIN `tools` t2 ON t2.id = r.related_tool_id
--  WHERE t1.slug IN (
--      'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
--      'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
--      'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
--      'microsoft-365'
--    )
--    AND t2.slug IN (
--      'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
--      'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
--      'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
--      'microsoft-365'
--    );
