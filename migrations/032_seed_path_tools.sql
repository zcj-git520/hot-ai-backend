-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 032：path_tool_relation（80 行，chapter_id=0 为路径级哨兵）
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 027 新建 path_tool_relation（path_id INT / chapter_id INT NOT NULL DEFAULT 0 / tool_id BIGINT UNSIGNED）
-- 数据来源: hotAI/seeds/path_tools.csv（80 行 = 路径级 16 + 章节级 64；38 个不同章节）
--
-- 说明:
--   1) chapter_id=0 表示整条路径「会用到」（PRD 的 0 哨兵），不 JOIN path_chapters 校验。
--   2) chapter_id<>0 的行用 LEFT JOIN path_chapters pc ON pc.id=v.chapter_id AND pc.path_id=v.path_id，
--      WHERE v.chapter_id = 0 OR pc.id IS NOT NULL —— 章节必须存在且属于该 path，否则该行不插入。
--   3) 额外 JOIN learning_paths lp ON lp.id=v.path_id：路径级哨兵行也保证 path_id 存在（防悬空）。
--   4) INSERT IGNORE 靠唯一键 (path_id, chapter_id, tool_id) 幂等。
--   5) 派生表字符串列显式 COLLATE utf8mb4_unicode_ci（配合 SET NAMES），避免与旧表 JOIN 的 collation 冲突。
--   6) 期望 80 行（路径级 16 / 章节级 64）、6/6 路径、38 个非空章节、13/19 工具；不足 80 说明有 chapter_id 不匹配
--      （如 006 章节 id 偏移）或 path_id / tool_slug 缺失，需排查后重跑。
--
-- 合并后校验见文件末尾 SELECT；回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 写入 80 条路径/章节-工具关系
--    - 路径必须存在（learning_paths）
--    - chapter_id<>0 时章节必须存在且属于该 path（LEFT JOIN + WHERE 校验）
-- ------------------------------------------------------------
INSERT IGNORE INTO `path_tool_relation` (`path_id`, `chapter_id`, `tool_id`, `note`, `sort_order`)
SELECT v.path_id, v.chapter_id, t.id, v.note, v.sort_order
FROM (
  SELECT
    1 AS path_id,
    0 AS chapter_id,
    'chatgpt' COLLATE utf8mb4_unicode_ci AS tool_slug,
    '入门必备 · 通用大模型' COLLATE utf8mb4_unicode_ci AS note,
    1 AS sort_order
  UNION ALL
  SELECT 1, 0, 'claude', '入门必备 · 长文本写作', 2
  UNION ALL
  SELECT 1, 0, 'notion-ai', '笔记与知识库整理', 3
  UNION ALL
  SELECT 1, 4, 'chatgpt', 'ChatGPT 实战应用主用工具', 4
  UNION ALL
  SELECT 1, 5, 'midjourney', 'AI 图像生成入门示例工具', 5
  UNION ALL
  SELECT 1, 5, 'dall-e-3', '直接自然语言出图，门槛更低', 6
  UNION ALL
  SELECT 1, 6, 'elevenlabs', 'AI 语音合成入门', 7
  UNION ALL
  SELECT 1, 6, 'suno', 'AI 音乐生成入门', 8
  UNION ALL
  SELECT 1, 7, 'chatgpt', 'AI 写作助手实战主用工具', 9
  UNION ALL
  SELECT 1, 7, 'notion-ai', '写作与文档整理', 10
  UNION ALL
  SELECT 1, 8, 'microsoft-365', '办公三件套里的 AI 助手', 11
  UNION ALL
  SELECT 1, 8, 'notion-ai', '文档与知识库提效', 12
  UNION ALL
  SELECT 1, 9, 'chatgpt', '工具选型对比时的参考基准', 13
  UNION ALL
  SELECT 1, 12, 'chatgpt', '综合实践项目', 14
  UNION ALL
  SELECT 1, 12, 'midjourney', '综合实践项目配图', 15
  UNION ALL
  SELECT 2, 0, 'chatgpt', '提示词工程主练工具', 1
  UNION ALL
  SELECT 2, 0, 'claude', '提示词工程进阶练习', 2
  UNION ALL
  SELECT 2, 14, 'chatgpt', '结构化提示词设计', 3
  UNION ALL
  SELECT 2, 18, 'chatgpt', '场景化提示词实战', 4
  UNION ALL
  SELECT 2, 18, 'claude', '场景化提示词实战', 5
  UNION ALL
  SELECT 2, 18, 'midjourney', '图像场景的提示词实战', 6
  UNION ALL
  SELECT 2, 19, 'notion-ai', '提示词模板库沉淀', 7
  UNION ALL
  SELECT 2, 20, 'claude', '高级技巧综合实践', 8
  UNION ALL
  SELECT 3, 0, 'cursor', 'AI 编程助手实战主用工具', 1
  UNION ALL
  SELECT 3, 0, 'copilot', 'AI 编程助手实战主用工具', 2
  UNION ALL
  SELECT 3, 0, 'codeium', '免费起步的编程助手', 3
  UNION ALL
  SELECT 3, 22, 'cursor', 'Cursor 基础使用', 4
  UNION ALL
  SELECT 3, 23, 'copilot', 'GitHub Copilot 实战', 5
  UNION ALL
  SELECT 3, 24, 'claude', '大段代码审查', 6
  UNION ALL
  SELECT 3, 24, 'copilot', 'AI 辅助代码审查', 7
  UNION ALL
  SELECT 3, 25, 'copilot', 'AI 生成单元测试', 8
  UNION ALL
  SELECT 3, 25, 'cursor', 'AI 生成单元测试', 9
  UNION ALL
  SELECT 3, 26, 'cursor', 'AI 辅助调试技巧', 10
  UNION ALL
  SELECT 3, 26, 'chatgpt', '报错排查与思路讨论', 11
  UNION ALL
  SELECT 3, 27, 'cursor', 'AI 重构代码', 12
  UNION ALL
  SELECT 3, 27, 'claude', '长上下文重构建议', 13
  UNION ALL
  SELECT 3, 30, 'cursor', '综合实战项目', 14
  UNION ALL
  SELECT 3, 30, 'copilot', '综合实战项目', 15
  UNION ALL
  SELECT 4, 0, 'midjourney', '本路径主用工具 · 图像生成', 1
  UNION ALL
  SELECT 4, 0, 'stable-diffusion', '开源本地部署', 2
  UNION ALL
  SELECT 4, 0, 'dall-e-3', '自然语言出图', 3
  UNION ALL
  SELECT 4, 0, 'leonardo-ai', '免费额度练手', 4
  UNION ALL
  SELECT 4, 32, 'midjourney', 'Midjourney 基础入门', 5
  UNION ALL
  SELECT 4, 33, 'midjourney', 'Midjourney 参数详解', 6
  UNION ALL
  SELECT 4, 34, 'stable-diffusion', 'Stable Diffusion 入门', 7
  UNION ALL
  SELECT 4, 35, 'midjourney', '提示词与风格控制', 8
  UNION ALL
  SELECT 4, 35, 'stable-diffusion', '提示词与风格控制', 9
  UNION ALL
  SELECT 4, 35, 'dall-e-3', '提示词与风格控制', 10
  UNION ALL
  SELECT 4, 36, 'stable-diffusion', 'ControlNet 使用技巧', 11
  UNION ALL
  SELECT 4, 37, 'stable-diffusion', 'LoRA 模型训练', 12
  UNION ALL
  SELECT 4, 38, 'stable-diffusion', '图像后期处理', 13
  UNION ALL
  SELECT 4, 38, 'leonardo-ai', '图像后期处理', 14
  UNION ALL
  SELECT 4, 39, 'midjourney', '商业应用场景', 15
  UNION ALL
  SELECT 4, 39, 'dall-e-3', '商业应用场景', 16
  UNION ALL
  SELECT 4, 42, 'midjourney', '综合创作项目', 17
  UNION ALL
  SELECT 4, 42, 'leonardo-ai', '综合创作项目', 18
  UNION ALL
  SELECT 5, 0, 'cursor', 'AI 应用开发主用编辑器', 1
  UNION ALL
  SELECT 5, 0, 'claude', '写代码与读文档的通用助手', 2
  UNION ALL
  SELECT 5, 45, 'chatgpt', 'LLM API 基础概念', 3
  UNION ALL
  SELECT 5, 45, 'claude', 'LLM API 基础概念', 4
  UNION ALL
  SELECT 5, 47, 'claude', 'Prompt 模板管理', 5
  UNION ALL
  SELECT 5, 49, 'cursor', 'Agent 智能体开发', 6
  UNION ALL
  SELECT 5, 49, 'claude', 'Agent 智能体开发', 7
  UNION ALL
  SELECT 5, 50, 'claude', 'RAG 检索增强生成', 8
  UNION ALL
  SELECT 5, 50, 'chatgpt', 'RAG 检索增强生成', 9
  UNION ALL
  SELECT 5, 60, 'cursor', '综合项目实战', 10
  UNION ALL
  SELECT 5, 60, 'claude', '综合项目实战', 11
  UNION ALL
  SELECT 6, 0, 'chatgpt', '数据分析通用助手', 1
  UNION ALL
  SELECT 6, 0, 'claude', '长报告与分析材料处理', 2
  UNION ALL
  SELECT 6, 62, 'copilot', '数据预处理脚本补全', 3
  UNION ALL
  SELECT 6, 63, 'chatgpt', 'AI 辅助数据探索', 4
  UNION ALL
  SELECT 6, 63, 'claude', 'AI 辅助数据探索', 5
  UNION ALL
  SELECT 6, 65, 'chatgpt', '自然语言查询数据', 6
  UNION ALL
  SELECT 6, 69, 'chatgpt', 'AI 报告生成', 7
  UNION ALL
  SELECT 6, 69, 'notion-ai', 'AI 报告生成与沉淀', 8
  UNION ALL
  SELECT 6, 69, 'microsoft-365', 'AI 报告生成（Word / Excel）', 9
  UNION ALL
  SELECT 6, 72, 'chatgpt', '数据故事讲述', 10
  UNION ALL
  SELECT 6, 72, 'claude', '数据故事讲述', 11
  UNION ALL
  SELECT 6, 73, 'chatgpt', '综合实战项目', 12
  UNION ALL
  SELECT 6, 73, 'claude', '综合实战项目', 13
) v
JOIN `learning_paths` lp ON lp.id = v.path_id
JOIN `tools` t ON t.slug = v.tool_slug
LEFT JOIN `path_chapters` pc ON pc.id = v.chapter_id AND pc.path_id = v.path_id
WHERE v.chapter_id = 0 OR pc.id IS NOT NULL;

-- ------------------------------------------------------------
-- 2. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 80（不足 80 说明有 path_id / chapter_id / tool_slug 未命中）
SELECT 'path_tool_relation 种子行数(期望80)' AS metric, COUNT(*) AS value
  FROM `path_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.path_id IN (1, 2, 3, 4, 5, 6)
   AND t.slug IN (
     'chatgpt', 'claude', 'notion-ai', 'midjourney', 'dall-e-3', 'elevenlabs',
     'suno', 'microsoft-365', 'cursor', 'copilot', 'codeium', 'stable-diffusion',
     'leonardo-ai'
   );

-- 期望 16 / 38 / 6
SELECT '路径级(chapter_id=0)行数(期望16)' AS metric, COUNT(*) AS value
  FROM `path_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.path_id IN (1, 2, 3, 4, 5, 6)
   AND r.chapter_id = 0
   AND t.slug IN (
     'chatgpt', 'claude', 'notion-ai', 'midjourney', 'dall-e-3', 'elevenlabs',
     'suno', 'microsoft-365', 'cursor', 'copilot', 'codeium', 'stable-diffusion',
     'leonardo-ai'
   );
SELECT '非空章节数(期望38)' AS metric, COUNT(DISTINCT r.chapter_id) AS value
  FROM `path_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.path_id IN (1, 2, 3, 4, 5, 6)
   AND r.chapter_id <> 0
   AND t.slug IN (
     'chatgpt', 'claude', 'notion-ai', 'midjourney', 'dall-e-3', 'elevenlabs',
     'suno', 'microsoft-365', 'cursor', 'copilot', 'codeium', 'stable-diffusion',
     'leonardo-ai'
   );
SELECT '覆盖路径数(期望6)' AS metric, COUNT(DISTINCT r.path_id) AS value
  FROM `path_tool_relation` r
  JOIN `tools` t ON t.id = r.tool_id
 WHERE r.path_id IN (1, 2, 3, 4, 5, 6)
   AND t.slug IN (
     'chatgpt', 'claude', 'notion-ai', 'midjourney', 'dall-e-3', 'elevenlabs',
     'suno', 'microsoft-365', 'cursor', 'copilot', 'codeium', 'stable-diffusion',
     'leonardo-ai'
   );

-- 期望 0（chapter_id 非 0 但不属于该 path_id，或章节不存在）
SELECT '章节不属于 path / 悬空章节的行数(期望0)' AS metric, COUNT(*) AS value
  FROM `path_tool_relation` r
  LEFT JOIN `path_chapters` pc ON pc.id = r.chapter_id
 WHERE r.chapter_id <> 0
   AND (pc.id IS NULL OR pc.path_id <> r.path_id);

-- 期望 0（悬空 path_id）
SELECT '悬空 path_id 行数(期望0)' AS metric, COUNT(*) AS value
  FROM `path_tool_relation` r
  LEFT JOIN `learning_paths` lp ON lp.id = r.path_id
 WHERE lp.id IS NULL;

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- DELETE r
--   FROM `path_tool_relation` r
--   JOIN `tools` t ON t.id = r.tool_id
--  WHERE r.path_id IN (1, 2, 3, 4, 5, 6)
--    AND t.slug IN (
--      'chatgpt', 'claude', 'notion-ai', 'midjourney', 'dall-e-3', 'elevenlabs',
--      'suno', 'microsoft-365', 'cursor', 'copilot', 'codeium', 'stable-diffusion',
--      'leonardo-ai'
--    );
