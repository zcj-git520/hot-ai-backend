-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 迁移 026：tools 加列 + 数据修正 + 合并 Notion AI + 建 tool_review_records
-- 版本: v1.0
-- 日期: 2026-12-22
-- 主题: 单主题「列/数据修复 + 缺表补建」；种子字段回填在 028，新关联表在 027
-- 前置: 013b（tools 审核字段）、014（tools.is_online）、020b（种子工具上线）已执行
-- 后续: 027（4 张关联表）→ 028~033（种子）
--
-- 说明:
--   1) tools 末尾追加 4 列（不写 AFTER；ADD COLUMN IF NOT EXISTS 幂等，MariaDB 11.8）：
--        pricing_model ENUM('free','freemium','paid','opensource') NULL
--        use_cases     JSON NULL
--        hot_rank      INT NOT NULL DEFAULT 0
--        aliases       JSON NULL
--      列名/类型与 028（种子 UPDATE）及 admin-svc 工具 CRUD、tool-svc 列表/详情 SQL 一致。
--   2) 数据修正（幂等，全表）：
--        - 清空假评分/假热度：rating / review_count / popularity / view_count → 0（popularity 列保留一个版本不 DROP）；
--        - updated_at = created_at：修正历史浏览（详情旧逻辑 +view_count）刷新的 updated_at。
--          注意顺序：先清指标（该 UPDATE 会把 updated_at 刷成 NOW()），再单独 UPDATE updated_at = created_at 覆盖回来；
--          显式给 updated_at 赋值不会触发 ON UPDATE CURRENT_TIMESTAMP。
--   3) 合并重复 Notion AI：删除重复行 slug='notion-ai-office'（原 id=20），保留 id=3 'notion-ai'（合并后工具数 19）。
--      notion-ai: keep id=3 pricing JSON (from id=3 original row); pricing_description from tools.csv (028)
--      （description / pricing_description 由 028 按 tools.csv 覆盖；本文件不动 id=3 的 pricing JSON）
--   4) 建 tool_review_records 表（原缺表，admin-svc 审核 approve/reject/request-revision 写记录用），
--      列与 internal/models/tool_review.go 一致：id, tool_id, admin_id, action, reason, created_at；KEY(tool_id)。
--      不加外键约束（审核记录为审计数据，不随工具删除级联）；tool_id 类型照抄 tools.id = BIGINT UNSIGNED。
--   5) 执行前请先全库 dump（mariadb-dump --single-transaction，PRD §7.1）；本文件同时在加列之后、改数据之前
--      固化一份表级快照 `tools_bak_026`（CREATE TABLE IF NOT EXISTS ... LIKE + INSERT IGNORE，幂等，重跑不覆盖），
--      便于按主键回放被清零的指标 / updated_at 与被删的 notion-ai-office 行。验收/回滚完成后可手工 DROP。
--   6) 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；SET NAMES utf8mb4 + utf8mb4_unicode_ci；幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. tools 末尾追加 4 列（IF NOT EXISTS 幂等；不写 AFTER，按顺序追加到表末尾）
-- ------------------------------------------------------------
ALTER TABLE `tools`
  ADD COLUMN IF NOT EXISTS `pricing_model` ENUM('free','freemium','paid','opensource') NULL DEFAULT NULL COMMENT '定价模式：free/freemium/paid/opensource',
  ADD COLUMN IF NOT EXISTS `use_cases` JSON NULL COMMENT '典型使用场景（JSON 字符串数组）',
  ADD COLUMN IF NOT EXISTS `hot_rank` INT NOT NULL DEFAULT 0 COMMENT '热度排序（1..19，数值越大越前）',
  ADD COLUMN IF NOT EXISTS `aliases` JSON NULL COMMENT '工具别名（JSON 字符串数组，兜底回填命中用）';

-- ------------------------------------------------------------
-- 1.5 执行前快照表（表级备份，放在加列之后 / 改数据之前，保证与 tools 列结构一致、可 INSERT IGNORE 幂等重跑）
--     首次执行固化当前 20 行（含 rating/review_count/popularity/view_count/updated_at 原值 与 notion-ai-office 行）；
--     重跑时已存在的行按主键忽略，不会覆盖首次快照。
--     说明：用 CREATE TABLE ... LIKE + INSERT IGNORE（而非 CREATE TABLE ... AS SELECT），避免 GTID/binlog 限制。
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `tools_bak_026` LIKE `tools`;
INSERT IGNORE INTO `tools_bak_026` SELECT * FROM `tools`;

-- ------------------------------------------------------------
-- 2. 数据修正（全表，幂等）
-- ------------------------------------------------------------
-- 2.1 清空假评分 / 假评测数 / 假热度 / 假浏览量（popularity 列保留不 DROP）
UPDATE `tools`
   SET `rating` = 0,
       `review_count` = 0,
       `popularity` = 0,
       `view_count` = 0;

-- 2.2 重置 updated_at = created_at（必须放在 2.1 之后：2.1 的 UPDATE 会触发 ON UPDATE CURRENT_TIMESTAMP）
UPDATE `tools`
   SET `updated_at` = `created_at`;

-- 2.3 合并重复 Notion AI：删除 notion-ai-office（原 id=20），保留 id=3 notion-ai
-- notion-ai: keep id=3 pricing JSON (from id=3 original row); pricing_description from tools.csv (028)
-- 说明：删除会经既有 FK ON DELETE CASCADE 清理 tool_tag_relations / tool_reviews / user_favorites / tool_hot_stats
--       中指向该工具的行（prompt_templates.tool_id 为 ON DELETE SET NULL）；029 会按 19 个种子 slug 重建标签关系。
DELETE FROM `tools` WHERE `slug` = 'notion-ai-office';

-- ------------------------------------------------------------
-- 3. 建 tool_review_records 表（缺表补建；字段与 models.ToolReviewRecord 一致）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `tool_review_records` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录ID，主键',
  `tool_id` BIGINT UNSIGNED NOT NULL COMMENT '工具ID（tools.id）',
  `admin_id` VARCHAR(100) NOT NULL DEFAULT '' COMMENT '操作人（X-Admin-ID，缺省 system）',
  `action` VARCHAR(30) NOT NULL DEFAULT '' COMMENT '动作：approve/reject/request_revision',
  `reason` VARCHAR(500) NOT NULL DEFAULT '' COMMENT '原因/备注（approve 为空串）',
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  KEY `idx_tool_id` (`tool_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='工具审核记录表（approve / reject / request_revision）';

-- ------------------------------------------------------------
-- 4. 校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 19（合并 notion-ai-office 后；若线上另有后台新建工具，以「= 原数量 - 1」为准）
SELECT 'tools 总数(期望19)' AS metric, COUNT(*) AS value FROM `tools`;
-- 期望 0
SELECT 'notion-ai-office 残留行数(期望0)' AS metric, COUNT(*) AS value FROM `tools` WHERE `slug` = 'notion-ai-office';
-- 期望 1（保留 id=3 notion-ai）
SELECT 'notion-ai(id=3) 存在数(期望1)' AS metric, COUNT(*) AS value FROM `tools` WHERE `slug` = 'notion-ai' AND `id` = 3;
-- 期望 19（rating/review_count/popularity/view_count 全为 0）
SELECT '四项指标全为 0 的工具数(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `rating` = 0 AND `review_count` = 0 AND `popularity` = 0 AND `view_count` = 0;
-- 期望 19（updated_at 已重置为 created_at）
SELECT 'updated_at = created_at 的工具数(期望19)' AS metric, COUNT(*) AS value
  FROM `tools`
 WHERE `updated_at` = `created_at`;
-- 期望 4 行：pricing_model / use_cases / hot_rank / aliases
SHOW COLUMNS FROM `tools` WHERE Field IN ('pricing_model', 'use_cases', 'hot_rank', 'aliases');
-- 期望 6 列：id / tool_id / admin_id / action / reason / created_at，且 KEY(tool_id) 存在
SHOW COLUMNS FROM `tool_review_records`;
SHOW INDEX FROM `tool_review_records` WHERE Key_name = 'idx_tool_id';

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；与 027~033 回滚逆序后执行；顺序很关键：先回放行 → 再删列 → 最后删快照表）
-- ------------------------------------------------------------
-- 1) 还原 tools 数据：优先用执行前全库 dump；或用本文件 1.5 的快照表按主键回放
--    （必须在本文件追加的 4 列还存在时执行，此时 tools 与 tools_bak_026 列结构一致；
--     恢复 rating/review_count/popularity/view_count/updated_at 原值 与被删的 notion-ai-office 行；
--     被 026 级联删除的 tool_tag_relations / tool_reviews 等子表行不在快照内，需从全库 dump 恢复）。
--    ⚠️ REPLACE = DELETE + INSERT，tools 被 tool_tag_relations/tool_reviews/user_favorites/tool_hot_stats
--       以 ON DELETE CASCADE 引用 —— 必须先关 FOREIGN_KEY_CHECKS，否则会连带清空这些子表：
-- SET FOREIGN_KEY_CHECKS = 0;
-- REPLACE INTO `tools` SELECT * FROM `tools_bak_026`;
-- SET FOREIGN_KEY_CHECKS = 1;
-- 2) 删审核记录表：
-- DROP TABLE IF EXISTS `tool_review_records`;
-- 3) 删 026 追加的 4 列（MariaDB 支持 DROP COLUMN IF EXISTS）：
-- ALTER TABLE `tools`
--   DROP COLUMN IF EXISTS `aliases`,
--   DROP COLUMN IF EXISTS `hot_rank`,
--   DROP COLUMN IF EXISTS `use_cases`,
--   DROP COLUMN IF EXISTS `pricing_model`;
-- 4) 删快照表（确认无需再回放后）：
-- DROP TABLE IF EXISTS `tools_bak_026`;
