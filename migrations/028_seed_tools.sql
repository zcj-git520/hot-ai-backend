-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 种子 028：19 个工具字段 + 2 个新标签
-- 版本: v1.0
-- 日期: 2026-12-22
-- 依赖: 026（tools 加列：pricing_model / use_cases / hot_rank / aliases）
-- 数据来源: hotAI/seeds/tools.csv（19 行，脚本生成，勿手改数值）
--
-- 说明:
--   1) tool_tags 10 -> 12：新增 audio-gen（音频生成）、office（办公）；旧 10 行（含 free/paid/chinese）保留不删、不用。
--   2) 19 条 UPDATE 按 slug 定位（tools.slug 唯一）；`pricing` 列不 UPDATE（沿用 id=3 原值）。
--   3) notion-ai: keep id=3 pricing JSON (from id=3 original row); pricing_description from tools.csv
--      description / pricing_description 以 tools.csv 为准；notion-ai 合并与删除 id=20 在 026 做，不在本文件。
--   4) created_at / updated_at 写在同一条 UPDATE 的同一字面量：updated_at 是 ON UPDATE CURRENT_TIMESTAMP，
--      若分步 UPDATE 会被刷成 NOW()。
--   5) 字符串列（slug）比较统一 utf8mb4_unicode_ci（SET NAMES + 本表列 collation 一致）。
--
-- 合并后校验见文件末尾 SELECT（期望: tool_tags=12, 19 个 slug 全命中且 hot_rank 1..19 唯一）。
-- 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. 新增 2 个标签（tool_tags 10 -> 12；uk_slug/uk_name 幂等）
-- ------------------------------------------------------------
INSERT IGNORE INTO `tool_tags` (`name`, `slug`) VALUES
  ('音频生成', 'audio-gen'),
  ('办公', 'office');

-- ------------------------------------------------------------
-- 2. 19 个工具字段（按 slug；created_at 与 updated_at 同一条 UPDATE、同一字面量）
-- ------------------------------------------------------------
-- chatgpt（ChatGPT，hot_rank=19）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('文案写作', '周报与总结', '代码辅助', '学习答疑', '方案头脑风暴'),
    `aliases`             = JSON_ARRAY('GPT', 'ChatGPT', 'OpenAI', 'GPT-4', 'GPT-5', 'GPT-6'),
    `description`         = 'OpenAI 的大型语言模型，写作、编程、学习都能用的通用助手。',
    `pricing_description` = '免费版每天有消息配额；Plus 版 $20/月不限量。',
    `hot_rank`            = 19,
    `created_at`          = '2026-11-16 15:19:34',
    `updated_at`          = '2026-11-16 15:19:34'
WHERE `slug` = 'chatgpt';
-- claude（Claude，hot_rank=18）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('长文写作', '长文档分析', '代码审查', '研究资料整理'),
    `aliases`             = JSON_ARRAY('Claude', 'Anthropic', 'Claude Code', 'Claude Opus', 'Claude Sonnet'),
    `description`         = 'Anthropic 的大型语言模型，擅长长文本理解、写作与代码。',
    `pricing_description` = '免费版有限配额；Pro 版 $20/月。',
    `hot_rank`            = 18,
    `created_at`          = '2026-11-15 15:19:34',
    `updated_at`          = '2026-11-15 15:19:34'
WHERE `slug` = 'claude';
-- midjourney（Midjourney，hot_rank=17）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('概念草图', '海报与 KV', '分镜与故事板', '风格探索'),
    `aliases`             = JSON_ARRAY('Midjourney', 'MJ'),
    `description`         = '以艺术风格见长的 AI 图像生成工具，概念图与风格探索首选。',
    `pricing_description` = '按生成次数计费，约 $10/月起；Basic / Standard / Pro 三档。',
    `hot_rank`            = 17,
    `created_at`          = '2026-11-14 15:19:34',
    `updated_at`          = '2026-11-14 15:19:34'
WHERE `slug` = 'midjourney';
-- copilot（GitHub Copilot，hot_rank=16）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('代码补全', '单元测试生成', '代码审查', '重复代码重构'),
    `aliases`             = JSON_ARRAY('GitHub Copilot', 'Copilot', 'GH Copilot'),
    `description`         = 'GitHub 的 AI 编程助手，在编辑器里实时补全代码与解释代码。',
    `pricing_description` = '个人版 $10/月，企业版另计。',
    `hot_rank`            = 16,
    `created_at`          = '2026-11-13 15:19:34',
    `updated_at`          = '2026-11-13 15:19:34'
WHERE `slug` = 'copilot';
-- cursor（Cursor，hot_rank=15）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('代码库问答', '多文件重构', 'AI 结对编程', '调试排错'),
    `aliases`             = JSON_ARRAY('Cursor', 'Cursor IDE'),
    `description`         = '基于 VS Code 的 AI 编辑器，能读懂代码库并做多文件改写。',
    `pricing_description` = '免费版每月 2000 次对话；Pro 版 $20/月。',
    `hot_rank`            = 15,
    `created_at`          = '2026-11-12 15:19:34',
    `updated_at`          = '2026-11-12 15:19:34'
WHERE `slug` = 'cursor';
-- sora（Sora，hot_rank=14）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('文生视频', '分镜短片', '创意广告片'),
    `aliases`             = JSON_ARRAY('Sora', 'OpenAI Sora'),
    `description`         = 'OpenAI 的文本生成视频模型，可生成最长约 60 秒的高质量视频。',
    `pricing_description` = '目前处于邀请制测试阶段。',
    `hot_rank`            = 14,
    `created_at`          = '2026-11-11 15:19:34',
    `updated_at`          = '2026-11-11 15:19:34'
WHERE `slug` = 'sora';
-- dall-e-3（DALL·E 3，hot_rank=13）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('配图生成', '概念插图', '社媒配图'),
    `aliases`             = JSON_ARRAY('DALL-E', 'DALL·E', 'DALL-E 3', 'DALL·E 3'),
    `description`         = 'OpenAI 的文本生成图像模型，指令理解强、出图质量高。',
    `pricing_description` = '按张付费，约 $0.04/张（1024×1024）。',
    `hot_rank`            = 13,
    `created_at`          = '2026-11-10 15:19:34',
    `updated_at`          = '2026-11-10 15:19:34'
WHERE `slug` = 'dall-e-3';
-- stable-diffusion（Stable Diffusion，hot_rank=12）
UPDATE `tools`
SET `pricing_model`       = 'opensource',
    `use_cases`           = JSON_ARRAY('本地部署出图', '风格定制', 'LoRA 训练', '批量素材'),
    `aliases`             = JSON_ARRAY('Stable Diffusion', 'SD', 'SDXL', 'Stable Diffusion WebUI'),
    `description`         = '开源的 AI 图像生成模型，可本地运行、完全可控。',
    `pricing_description` = '开源免费；社区托管 / 专业版另计。',
    `hot_rank`            = 12,
    `created_at`          = '2026-11-09 15:19:34',
    `updated_at`          = '2026-11-09 15:19:34'
WHERE `slug` = 'stable-diffusion';
-- runway（Runway，hot_rank=11）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('文生视频', '视频特效', '背景移除', '动态海报'),
    `aliases`             = JSON_ARRAY('Runway', 'Runway ML', 'Runway Gen-2', 'Gen-2'),
    `description`         = 'AI 视频生成与编辑平台，支持特效、背景移除、帧插值等。',
    `pricing_description` = '免费版每月 6 分钟；Gen-2 版 $12/月。',
    `hot_rank`            = 11,
    `created_at`          = '2026-11-08 15:19:34',
    `updated_at`          = '2026-11-08 15:19:34'
WHERE `slug` = 'runway';
-- suno（Suno，hot_rank=10）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('背景音乐', '歌曲创作', '短视频配乐'),
    `aliases`             = JSON_ARRAY('Suno', 'Suno AI'),
    `description`         = '用文字描述生成歌曲的 AI 音乐工具。',
    `pricing_description` = '免费版每天 10 首；Unlimited 版 $10/月。',
    `hot_rank`            = 10,
    `created_at`          = '2026-11-07 15:19:34',
    `updated_at`          = '2026-11-07 15:19:34'
WHERE `slug` = 'suno';
-- leonardo-ai（Leonardo AI，hot_rank=9）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('概念设计', '游戏素材', '角色设定', '快速出图'),
    `aliases`             = JSON_ARRAY('Leonardo AI', 'Leonardo'),
    `description`         = '面向创作者的 AI 图像平台，模型丰富、免费额度友好。',
    `pricing_description` = '免费版每天 150 tokens；Pro 版 $10/月。',
    `hot_rank`            = 9,
    `created_at`          = '2026-11-06 15:19:34',
    `updated_at`          = '2026-11-06 15:19:34'
WHERE `slug` = 'leonardo-ai';
-- notion-ai（Notion AI，hot_rank=8）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('会议纪要', '文档总结', '知识库问答', '笔记整理'),
    `aliases`             = JSON_ARRAY('Notion AI', 'Notion'),
    `description`         = 'Notion 集成的 AI 助手，写作、总结、翻译、整理一站完成。',
    `pricing_description` = 'Notion 套餐内包含，单独 $10/月。',
    `hot_rank`            = 8,
    `created_at`          = '2026-11-05 15:19:34',
    `updated_at`          = '2026-11-05 15:19:34'
WHERE `slug` = 'notion-ai';
-- elevenlabs（ElevenLabs，hot_rank=7）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('语音配音', '有声书', '多语种旁白', '声音克隆'),
    `aliases`             = JSON_ARRAY('ElevenLabs', 'Eleven Labs'),
    `description`         = 'AI 语音合成工具，生成逼真自然人声，支持多语言。',
    `pricing_description` = '免费版每月 10 分钟；Creator 版 $22/月。',
    `hot_rank`            = 7,
    `created_at`          = '2026-11-04 15:19:34',
    `updated_at`          = '2026-11-04 15:19:34'
WHERE `slug` = 'elevenlabs';
-- pika（Pika Labs，hot_rank=6）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('短视频生成', '视频风格转换', '动态表情'),
    `aliases`             = JSON_ARRAY('Pika Labs', 'Pika'),
    `description`         = '操作简单的 AI 视频生成工具，支持文生视频与风格转换。',
    `pricing_description` = '免费版每天 30 次；Pro 版 $12/月。',
    `hot_rank`            = 6,
    `created_at`          = '2026-11-03 15:19:34',
    `updated_at`          = '2026-11-03 15:19:34'
WHERE `slug` = 'pika';
-- jasper（Jasper，hot_rank=5）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('营销文案', '广告投放素材', '多语言文案'),
    `aliases`             = JSON_ARRAY('Jasper', 'Jasper AI'),
    `description`         = '专为营销文案设计的 AI 写作工具，提供 50+ 模板。',
    `pricing_description` = '免费试用 5 天；Creator 版 $49/月。',
    `hot_rank`            = 5,
    `created_at`          = '2026-11-02 15:19:34',
    `updated_at`          = '2026-11-02 15:19:34'
WHERE `slug` = 'jasper';
-- grammarly（Grammarly，hot_rank=4）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('英文润色', '语法检查', '邮件改写'),
    `aliases`             = JSON_ARRAY('Grammarly'),
    `description`         = '智能语法检查与写作优化工具，英文写作必备。',
    `pricing_description` = '免费版基础检查；Premium 版 $12/月。',
    `hot_rank`            = 4,
    `created_at`          = '2026-11-01 15:19:34',
    `updated_at`          = '2026-11-01 15:19:34'
WHERE `slug` = 'grammarly';
-- copy-ai（Copy.ai，hot_rank=3）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('社媒文案', '博客初稿', '营销短文案'),
    `aliases`             = JSON_ARRAY('Copy.ai', 'CopyAI'),
    `description`         = '快速生成营销文案、社媒内容与博客文章的写作工具。',
    `pricing_description` = '免费版每周 10 次；Team 版 $36/月/用户。',
    `hot_rank`            = 3,
    `created_at`          = '2026-10-31 15:19:34',
    `updated_at`          = '2026-10-31 15:19:34'
WHERE `slug` = 'copy-ai';
-- codeium（Codeium，hot_rank=2）
UPDATE `tools`
SET `pricing_model`       = 'freemium',
    `use_cases`           = JSON_ARRAY('代码补全', '聊天式编程', '多 IDE 辅助'),
    `aliases`             = JSON_ARRAY('Codeium', 'Windsurf'),
    `description`         = '免费的 AI 编程助手，支持 70+ 语言与主流 IDE。',
    `pricing_description` = '个人使用完全免费（企业版另计）。',
    `hot_rank`            = 2,
    `created_at`          = '2026-10-30 15:19:34',
    `updated_at`          = '2026-10-30 15:19:34'
WHERE `slug` = 'codeium';
-- microsoft-365（Microsoft 365 Copilot，hot_rank=1）
UPDATE `tools`
SET `pricing_model`       = 'paid',
    `use_cases`           = JSON_ARRAY('Word 文档撰写', 'Excel 数据分析', 'PPT 生成', '邮件总结'),
    `aliases`             = JSON_ARRAY('Microsoft 365 Copilot', 'M365 Copilot', 'Office Copilot', 'Microsoft Copilot', 'Copilot 365'),
    `description`         = '集成在 Word / Excel / PPT 里的 AI 办公助手。',
    `pricing_description` = 'Microsoft 365 套餐内包含，单独 $30/月/用户。',
    `hot_rank`            = 1,
    `created_at`          = '2026-10-29 15:19:34',
    `updated_at`          = '2026-10-29 15:19:34'
WHERE `slug` = 'microsoft-365';

-- ------------------------------------------------------------
-- 3. 合并后校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 12（旧 10 个 + 本次 2 个；若后台另建过标签则 >= 12）
SELECT 'tool_tags 总数(期望12)' AS metric, COUNT(*) AS value FROM `tool_tags`;

-- 期望 19 / hot_rank 1..19 唯一
SELECT '19 个种子工具 hot_rank 在 1..19 且非空的数量(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `slug` IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
   AND `hot_rank` BETWEEN 1 AND 19;
SELECT '19 个种子工具 hot_rank 去重数(期望19)' AS metric, COUNT(DISTINCT `hot_rank`) AS value
  FROM `tools`
 WHERE `slug` IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
);

-- 期望 19 / 19 / 19（新列全部有值；updated_at 与 created_at 同值）
SELECT '19 个种子工具 pricing_model 非空数(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `slug` IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
   AND `pricing_model` IN ('free', 'freemium', 'paid', 'opensource');
SELECT '19 个种子工具 use_cases/aliases JSON 数组非空数(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `slug` IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
   AND JSON_LENGTH(`use_cases`) >= 1
   AND JSON_LENGTH(`aliases`) >= 1;
SELECT '19 个种子工具 created_at=updated_at 数(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `slug` IN (
  'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
  'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
  'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
  'microsoft-365'
)
   AND `created_at` = `updated_at`;

-- 逐一核对（可选）：按 hot_rank 降序查看 19 行
-- SELECT `slug`, `hot_rank`, `pricing_model`, JSON_LENGTH(`use_cases`) AS uc, JSON_LENGTH(`aliases`) AS al, `created_at`, `updated_at`
--   FROM `tools` WHERE `slug` IN (19 个 slug) ORDER BY `hot_rank` DESC;

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；整批回滚按 033 -> 032 -> 031 -> 030 -> 029 -> 028 逆序执行）
-- ------------------------------------------------------------
-- 1) 删除本次新增的 2 个标签（029 的回滚先删关系；tool_tag_relations 对 tool_tags 有 FK ON DELETE CASCADE）
-- DELETE FROM `tool_tags` WHERE `slug` IN ('audio-gen', 'office');
-- 2) 026 新增的 4 列恢复默认（仅 19 个种子工具；若 026 一并回滚则直接删列）
-- UPDATE `tools`
--    SET `pricing_model` = NULL, `use_cases` = NULL, `hot_rank` = 0, `aliases` = NULL
--  WHERE `slug` IN (
--   'chatgpt', 'claude', 'midjourney', 'copilot', 'cursor', 'sora',
--   'dall-e-3', 'stable-diffusion', 'runway', 'suno', 'leonardo-ai', 'notion-ai',
--   'elevenlabs', 'pika', 'jasper', 'grammarly', 'copy-ai', 'codeium',
--   'microsoft-365'
-- );
-- 3) description / pricing_description / created_at / updated_at：本文件覆盖了 026 之后的文案与时间戳，
--    SQL 无法还原执行前状态；需要完整还原时从执行前全库 dump（PRD §7.1 要求执行前先 dump）按 slug 恢复。
