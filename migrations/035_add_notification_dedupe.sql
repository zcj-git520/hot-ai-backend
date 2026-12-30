-- ======================================================
-- AI 热点追踪平台 - 文章推送模块 · 迁移 035：notifications 去重键
-- 版本: v1.0
-- 日期: 2026-12-28
-- 主题: 单主题「notifications 表适配文章推送」
-- 前置: 034（建推送基础表）；008b（建 notifications 表）
-- 依赖: 无（只改 notifications 一张既有表）
--
-- 说明:
--   1) 为什么需要去重键：notifications 表原本没有唯一约束，
--      同一篇文章重复推送会写重复行（用户看到一堆一样的通知）。
--      本期补 dedupe_key VARCHAR(191) NULL + UNIQUE KEY uk_dedupe。
--   2) 存量行的 dedupe_key 为 NULL —— MySQL/MariaDB 的唯一索引把 NULL
--      视为互不相同，多行 NULL 不冲突，可以安全加索引，无需先洗数据。
--   3) type / action_target_type 是 VARCHAR(50) 而非 ENUM，
--      「article」取值不需要改列定义；这里只更新列注释以说明取值范围。
--   4) 幂等可重复执行：
--      - ADD COLUMN 用 information_schema.COLUMNS 判定后 PREPARE/EXECUTE
--        （照抄 migrations/022_dedupe_articles.sql:64-79 的幂等写法；
--          MySQL 的 ALTER TABLE 不支持 ADD COLUMN IF NOT EXISTS，
--          所以不能用那个语法，必须走判定 + 动态 DDL）
--      - ADD UNIQUE KEY 同样用 information_schema.STATISTICS 判定
--   5) VARCHAR(191) 而非更长：utf8mb4 下 191 字符 = 764 字节，
--      正好在 InnoDB COMPACT 行格式的 767 字节索引前缀限制内
--      （与 migrations/022 里 original_url 用 255 前缀索引同源考量）。
-- 约定: 不写 USE / 库名限定（由执行方选库）；utf8mb4 + utf8mb4_unicode_ci。
-- 回滚 SQL 见文件末尾注释段。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. dedupe_key 列（幂等：先查 information_schema 再动态 DDL）
-- ------------------------------------------------------------
SET @col_exists := (
  SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE()
     AND TABLE_NAME = 'notifications'
     AND COLUMN_NAME = 'dedupe_key'
);

SET @ddl := IF(@col_exists = 0,
  'ALTER TABLE `notifications` ADD COLUMN `dedupe_key` VARCHAR(191) NULL COMMENT ''去重键：同一文章对同一用户只写一行（如 article:123:user-abc）''',
  'DO 0');

PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- ------------------------------------------------------------
-- 2. uk_dedupe 唯一索引（幂等：先查 information_schema 再动态 DDL）
--    同一文章对同一用户的站内通知只写一行 —— 幂等由数据库唯一约束保证，
--    不靠「先查后写」（并发下必然漏）。
-- ------------------------------------------------------------
SET @idx_exists := (
  SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE()
     AND TABLE_NAME = 'notifications'
     AND INDEX_NAME = 'uk_dedupe'
);

SET @ddl := IF(@idx_exists = 0,
  'ALTER TABLE `notifications` ADD UNIQUE KEY `uk_dedupe` (`dedupe_key`)',
  'DO 0');

PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- ------------------------------------------------------------
-- 3. 更新 type / action_target_type 的列注释（说明新增的 article 取值）
--    这两列是 VARCHAR(50) 而非 ENUM，取值不受约束，只是把注释写清楚。
--    MODIFY COLUMN 本身幂等（重复执行结果一致）。
-- ------------------------------------------------------------
ALTER TABLE `notifications`
  MODIFY COLUMN `type` VARCHAR(50) NOT NULL COMMENT '通知类型：article/review/comment/template',
  MODIFY COLUMN `action_target_type` VARCHAR(50) DEFAULT NULL COMMENT '关联对象类型：article/tool/profession/learningPath';

-- ------------------------------------------------------------
-- 校验
-- ------------------------------------------------------------
SELECT 'dedupe_key 列' AS item, COUNT(*) AS n
  FROM information_schema.COLUMNS
 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'notifications' AND COLUMN_NAME = 'dedupe_key'
UNION ALL
SELECT 'uk_dedupe 索引', COUNT(*)
  FROM information_schema.STATISTICS
 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'notifications' AND INDEX_NAME = 'uk_dedupe';

-- ------------------------------------------------------------
-- 回滚 SQL
-- ------------------------------------------------------------
-- ALTER TABLE `notifications` DROP INDEX `uk_dedupe`;
-- ALTER TABLE `notifications` DROP COLUMN `dedupe_key`;
-- ALTER TABLE `notifications`
--   MODIFY COLUMN `type` VARCHAR(50) NOT NULL COMMENT '通知类型：review/comment/template',
--   MODIFY COLUMN `action_target_type` VARCHAR(50) DEFAULT NULL COMMENT '关联对象类型';
