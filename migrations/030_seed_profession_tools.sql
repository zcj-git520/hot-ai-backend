-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 030：profession_tool_relation（42 行）
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 027 新建 profession_tool_relation（profession_id INT / tool_id BIGINT UNSIGNED）
-- 数据来源: hotAI/seeds/profession_tools.csv（42 行）
--
-- 说明:
--   1) 派生表 v(profession, tool_slug, scene_label, reason, sort_order) 按 professions.name -> id、
--      tools.slug -> id 映射；professions 加 AND p.status = 1（status 列见 003 建表：1=已发布）。
--   2) INSERT IGNORE 靠唯一键 (profession_id, tool_id) 幂等；重跑不会新增行。
--   3) 不写 profession_transition_advice.recommended_tools JSON（由 profession-svc 从本关系表派生）。
--   4) 派生表字符串列显式 COLLATE utf8mb4_unicode_ci（配合 SET NAMES），避免与 utf8mb4_unicode_ci 旧表 JOIN 时
--      MariaDB 11.8 默认 uca1400 / MySQL 8 默认 0900 触发 Illegal mix of collations。
--
-- 合并后校验见文件末尾 SELECT（期望: 42 行、9 职业各 3-5、19/19 工具覆盖；不足 42 说明职业名/status 对不上）。
-- 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 写入 42 条职业-工具关系（derived table JOIN professions / tools 取 id）
-- ------------------------------------------------------------
INSERT IGNORE INTO `profession_tool_relation` (`profession_id`, `tool_id`, `scene_label`, `reason`, `sort_order`)
SELECT p.id, t.id, v.scene_label, v.reason, v.sort_order
FROM (
  SELECT
    '设计师' COLLATE utf8mb4_unicode_ci AS profession,
    'midjourney' COLLATE utf8mb4_unicode_ci AS tool_slug,
    '海报与 KV' COLLATE utf8mb4_unicode_ci AS scene_label,
    '设计师 · 转型必备 —— 概念图与风格探索首选' COLLATE utf8mb4_unicode_ci AS reason,
    1 AS sort_order
  UNION ALL
  SELECT '设计师', 'dall-e-3', '概念插图', '设计师 · 入门友好 —— 直接用自然语言出图', 2
  UNION ALL
  SELECT '设计师', 'leonardo-ai', '游戏与概念设计', '设计师 · 免费额度足 —— 日常高频出图', 3
  UNION ALL
  SELECT '设计师', 'runway', '动态视觉', '设计师 · 补齐视频能力 —— 出图后生成动态短片', 4
  UNION ALL
  SELECT '设计师', 'stable-diffusion', '本地出图', '设计师 · 开源可控 —— 本地部署定制风格', 5
  UNION ALL
  SELECT '程序员', 'copilot', '日常编码', '程序员 · 渗透率最高 —— 编辑器里实时补全', 1
  UNION ALL
  SELECT '程序员', 'cursor', '代码库问答与重构', '程序员 · AI 结对编程 —— 多文件改写', 2
  UNION ALL
  SELECT '程序员', 'codeium', '免费补全', '程序员 · 零成本起步 —— 个人完全免费', 3
  UNION ALL
  SELECT '程序员', 'chatgpt', '排错与方案', '程序员 · 通用助手 —— 报错排查与方案讨论', 4
  UNION ALL
  SELECT '程序员', 'claude', '代码审查', '程序员 · 长上下文 —— 大段代码审查与重构', 5
  UNION ALL
  SELECT '运营专员', 'chatgpt', '活动文案', '运营 · 通用提效 —— 文案、脚本、方案一把抓', 1
  UNION ALL
  SELECT '运营专员', 'copy-ai', '社媒文案', '运营 · 批量产出 —— 多平台文案模板', 2
  UNION ALL
  SELECT '运营专员', 'grammarly', '英文润色', '运营 · 出海内容 —— 英文邮件与文案润色', 3
  UNION ALL
  SELECT '运营专员', 'dall-e-3', '活动配图', '运营 · 快速配图 —— 活动海报与社媒配图', 4
  UNION ALL
  SELECT '运营专员', 'suno', '短视频配乐', '运营 · 一条文案配一首歌', 5
  UNION ALL
  SELECT '文案策划', 'chatgpt', '文案初稿', '文案 · 日常高频 —— 初稿与改稿都靠它', 1
  UNION ALL
  SELECT '文案策划', 'claude', '长文与改稿', '文案 · 长文本优势 —— 长稿改写更稳', 2
  UNION ALL
  SELECT '文案策划', 'jasper', '营销文案', '文案 · 模板化产出 —— 50+ 营销模板', 3
  UNION ALL
  SELECT '文案策划', 'grammarly', '英文润色', '文案 · 英文校稿 —— 语法与语气检查', 4
  UNION ALL
  SELECT '文案策划', 'copy-ai', '多平台文案', '文案 · 多平台适配 —— 社媒/博客/广告一次生成', 5
  UNION ALL
  SELECT '数据分析师', 'chatgpt', '取数问答与结论', '数据分析 · 用自然语言问数据、写结论', 1
  UNION ALL
  SELECT '数据分析师', 'claude', '长报告分析', '数据分析 · 长报告与多表材料分析', 2
  UNION ALL
  SELECT '数据分析师', 'microsoft-365', 'Excel 分析', '数据分析 · Excel 里的 AI 助手', 3
  UNION ALL
  SELECT '数据分析师', 'copilot', 'Python 脚本补全', '数据分析 · 写取数/清洗脚本更快', 4
  UNION ALL
  SELECT '数据分析师', 'notion-ai', '报告整理', '数据分析 · 把分析过程沉淀成文档', 5
  UNION ALL
  SELECT '产品经理', 'chatgpt', '需求文档与竞品分析', '产品 · 通用助手 —— 需求、竞品、脑暴', 1
  UNION ALL
  SELECT '产品经理', 'claude', '长文档总结', '产品 · 长材料阅读 —— 访谈与报告总结', 2
  UNION ALL
  SELECT '产品经理', 'notion-ai', '会议纪要与知识库', '产品 · 文档协作 —— 纪要与知识库问答', 3
  UNION ALL
  SELECT '产品经理', 'microsoft-365', 'PPT 与周报', '产品 · 办公三件套里的 AI 助手', 4
  UNION ALL
  SELECT '客服代表', 'chatgpt', '话术生成与改写', '客服 · 话术库与回复改写', 1
  UNION ALL
  SELECT '客服代表', 'claude', '长对话总结', '客服 · 长会话总结与工单提炼', 2
  UNION ALL
  SELECT '客服代表', 'elevenlabs', '语音播报', '客服 · 语音工单与播报', 3
  UNION ALL
  SELECT '客服代表', 'grammarly', '英文客服邮件', '客服 · 英文邮件润色', 4
  UNION ALL
  SELECT '市场营销', 'chatgpt', '营销方案', '市场 · 策略与创意脑暴', 1
  UNION ALL
  SELECT '市场营销', 'jasper', '广告文案', '市场 · 投放素材批量产出', 2
  UNION ALL
  SELECT '市场营销', 'midjourney', '广告视觉', '市场 · 品牌与广告主视觉', 3
  UNION ALL
  SELECT '市场营销', 'sora', '短视频广告', '市场 · 文生视频做广告短片', 4
  UNION ALL
  SELECT '市场营销', 'pika', '轻量短视频', '市场 · 快速出社媒短视频', 5
  UNION ALL
  SELECT '人力资源', 'chatgpt', 'JD 与面试题', 'HR · 岗位描述与面试题生成', 1
  UNION ALL
  SELECT '人力资源', 'claude', '简历筛选总结', 'HR · 多份简历对比与摘要', 2
  UNION ALL
  SELECT '人力资源', 'notion-ai', '制度文档整理', 'HR · 制度与流程文档沉淀', 3
  UNION ALL
  SELECT '人力资源', 'grammarly', '英文 JD 润色', 'HR · 英文岗位描述与邮件润色', 4
) v
JOIN `professions` p ON p.name = v.profession AND p.status = 1
JOIN `tools` t ON t.slug = v.tool_slug;

-- ------------------------------------------------------------
-- 2. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 42（不足 42：检查 professions.name 是否 9 个名称齐全且 status=1、tools.slug 19 个是否齐全）
SELECT 'profession_tool_relation 种子行数(期望42)' AS metric, COUNT(*) AS value
  FROM `profession_tool_relation` r
  JOIN `professions` p ON p.id = r.profession_id
  JOIN `tools` t ON t.id = r.tool_id
 WHERE p.name IN ('设计师', '程序员', '运营专员', '文案策划', '数据分析师', '产品经理', '客服代表', '市场营销', '人力资源')
   AND t.slug IN (
    'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
    'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
    'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
    'microsoft-365'
  );

-- 期望 9 / 19
SELECT '覆盖职业数(期望9)' AS metric, COUNT(DISTINCT r.profession_id) AS value
  FROM `profession_tool_relation` r
  JOIN `professions` p ON p.id = r.profession_id
  JOIN `tools` t ON t.id = r.tool_id
 WHERE p.name IN ('设计师', '程序员', '运营专员', '文案策划', '数据分析师', '产品经理', '客服代表', '市场营销', '人力资源')
   AND t.slug IN (
    'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
    'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
    'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
    'microsoft-365'
  );
SELECT '覆盖工具数(期望19)' AS metric, COUNT(DISTINCT r.tool_id) AS value
  FROM `profession_tool_relation` r
  JOIN `professions` p ON p.id = r.profession_id
  JOIN `tools` t ON t.id = r.tool_id
 WHERE p.name IN ('设计师', '程序员', '运营专员', '文案策划', '数据分析师', '产品经理', '客服代表', '市场营销', '人力资源')
   AND t.slug IN (
    'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
    'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
    'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
    'microsoft-365'
  );

-- 期望：设计师 5 / 程序员 5 / 运营专员 5 / 文案策划 5 / 数据分析师 5 / 产品经理 4 / 客服代表 4 / 市场营销 5 / 人力资源 4
SELECT p.`name` AS profession, COUNT(*) AS tool_count
  FROM `profession_tool_relation` r
  JOIN `professions` p ON p.id = r.profession_id
 WHERE p.name IN ('设计师', '程序员', '运营专员', '文案策划', '数据分析师', '产品经理', '客服代表', '市场营销', '人力资源')
 GROUP BY p.`id`, p.`name`
 ORDER BY p.`sort_order`, p.`id`;

-- 期望 0（悬空 profession_id / tool_id）
SELECT '悬空 profession_id 行数(期望0)' AS metric, COUNT(*) AS value
  FROM `profession_tool_relation` r
  LEFT JOIN `professions` p ON p.id = r.profession_id
 WHERE p.id IS NULL;
SELECT '悬空 tool_id 行数(期望0)' AS metric, COUNT(*) AS value
  FROM `profession_tool_relation` r
  LEFT JOIN `tools` t ON t.id = r.tool_id
 WHERE t.id IS NULL;

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- DELETE r
--   FROM `profession_tool_relation` r
--   JOIN `professions` p ON p.id = r.profession_id
--   JOIN `tools` t ON t.id = r.tool_id
--  WHERE p.name IN ('设计师', '程序员', '运营专员', '文案策划', '数据分析师', '产品经理', '客服代表', '市场营销', '人力资源')
--    AND t.slug IN (
--      'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
--      'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
--      'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
--      'microsoft-365'
--    );
