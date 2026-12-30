-- ======================================================
-- AI 热点追踪平台 - 文章推送模块 · 迁移 034：4 张推送基础表
-- 版本: v1.0
-- 日期: 2026-12-28
-- 主题: 单主题「文章推送底座」（新建表，无存量数据；不改任何既有表/列）
-- 依赖: 无（users / articles / notifications 均为既有表，本文件不建外键约束）
--
-- 说明:
--   1) 全部是**新增表** → 回滚 = 按依赖倒序 DROP 4 张新表，不触碰任何存量表/列
--      → 零数据风险，可随时重跑。
--   2) 全部 CREATE TABLE IF NOT EXISTS → 幂等可重复执行。
--   3) 幂等锚点（唯一键）就是防重发的最终裁决者，不靠「先查后写」：
--        email_deliveries.uk_delivery        (user_id, channel, period)
--            → 同一用户 + 同一渠道 + 同一时间窗（小时桶）只可能有一行
--            → 「同一用户每小时最多 1 封」由数据库层保证
--        article_digest_items.uk_user_article (user_id, article_id)
--            → 同一篇文章对同一用户只入队一次（邮件侧去重）
--        article_digest_items.uk_delivery_article (delivery_id, article_id)
--            → 同一篇文章在同一封邮件里只出现一次
--        email_unsubscribes.uk_user_scope    (user_id, scope)
--            → 重复退订幂等（重复点同一条链接不报错）
--        article_publish_events.uk_article_event (article_id, event_type)
--            → 同一篇文章同一事件只入 outbox 一次
--   4) article_digest_items.delivery_id 允许 NULL：
--      NULL = 「已入队待发」（还没落到某一封邮件上）；
--      非 NULL = 「已归属某一封邮件」。
--      MySQL/MariaDB 唯一索引把 NULL 视为互不相同，
--      所以 uk_delivery_article 允许多行 delivery_id=NULL（待发队列），
--      同时仍能挡住「同一封邮件里重复出现同一篇」。
--   5) 列类型对齐既有表：
--        users.id       VARCHAR(36)   → user_id VARCHAR(36)
--        articles.id    BIGINT（有符号，signed） → article_id BIGINT
--        notifications.user_id VARCHAR(100) —— 通知表另按其既有列宽写
--   6) 全部显式 ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
--      （避免 MariaDB 默认 utf8mb4_uca1400_ai_ci 与旧表 JOIN 报 Illegal mix of collations）。
--   7) 无存量数据修改，无需执行前快照。
-- 约定: 不写 USE / 库名限定（由执行方选库）；SET NAMES utf8mb4 + utf8mb4_unicode_ci。
-- 回滚 SQL 见文件末尾注释段。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. email_deliveries 投递记录（邮件批次台账 + 每小时额度抢占）
--    「同一用户每小时最多 1 封」靠 uk_delivery 落地：
--    发信前先 INSERT IGNORE 抢占 (user_id, channel, period)，
--    period = 该封邮件所属的小时桶（如 2026-12-28T15，Asia/Shanghai）。
--    抢到 → 本小时额度归我，这封我发；抢不到 → 本小时已发过，
--    新文章留在 article_digest_items 里等下一封汇总邮件。
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `email_deliveries` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `user_id` VARCHAR(36) NOT NULL COMMENT '用户ID（users.id）',
  `channel` VARCHAR(20) NOT NULL COMMENT '投递渠道：new_content/weekly_digest',
  `period` VARCHAR(20) NOT NULL COMMENT '投递时间窗（小时桶，如 2026-12-28T15；周报为 ISO 周 2026-W52）',
  `status` VARCHAR(16) NOT NULL DEFAULT 'pending' COMMENT '状态：pending/sent/failed/skipped',
  `article_count` INT NOT NULL DEFAULT 0 COMMENT '本封包含的文章数',
  `error_msg` VARCHAR(500) DEFAULT NULL COMMENT '最近一次失败原因',
  `sent_at` DATETIME DEFAULT NULL COMMENT '发送成功时间',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_delivery` (`user_id`, `channel`, `period`),
  KEY `idx_status_created` (`status`, `created_at`),
  KEY `idx_user_channel` (`user_id`, `channel`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='邮件投递记录表（幂等锚点：每用户每渠道每时间窗唯一）';

-- ------------------------------------------------------------
-- 2. article_digest_items 投递条目明细（哪篇文章待发/已发给谁）
--    delivery_id IS NULL = 已入队待发；非 NULL = 已归属某一封邮件。
--    uk_user_article 保证「同一篇文章对同一用户只推一次」。
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `article_digest_items` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `delivery_id` BIGINT UNSIGNED DEFAULT NULL COMMENT '所属投递记录ID（email_deliveries.id）；NULL=待发',
  `article_id` BIGINT NOT NULL COMMENT '文章ID（articles.id）',
  `user_id` VARCHAR(36) NOT NULL COMMENT '用户ID（users.id）',
  `rank` INT NOT NULL DEFAULT 0 COMMENT '邮件内排序位次，小的在前',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_article` (`user_id`, `article_id`),
  UNIQUE KEY `uk_delivery_article` (`delivery_id`, `article_id`),
  KEY `idx_delivery` (`delivery_id`),
  KEY `idx_article` (`article_id`),
  KEY `idx_user_pending` (`user_id`, `delivery_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='投递条目明细表（幂等锚点：用户×文章唯一）';

-- ------------------------------------------------------------
-- 3. email_unsubscribes 退订名单（合规事实，带时间戳与来源，可审计）
--    与 users.preferences.email_notifications 的区别：
--    preferences 存的是「订阅意愿」，本表存的是「已经退订」这个事实。
--    《互联网电子邮件服务管理办法》第十四条要求提供拒绝继续接收的联系方式，
--    且该联系方式 30 日内有效 → 需要带时间戳的独立记录，而不是一个布尔开关。
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `email_unsubscribes` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `user_id` VARCHAR(36) NOT NULL COMMENT '用户ID（users.id）',
  `email` VARCHAR(100) NOT NULL COMMENT '退订时使用的邮箱',
  `scope` VARCHAR(32) NOT NULL COMMENT '退订范围：all/new_content/weekly_digest/system_update',
  `token_hash` CHAR(64) DEFAULT NULL COMMENT '退订链接 token 的 SHA-256（审计用，不存明文 token）',
  `source` VARCHAR(32) NOT NULL DEFAULT 'link' COMMENT '来源：link/preference/admin/migration',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '退订时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_scope` (`user_id`, `scope`),
  KEY `idx_email` (`email`),
  KEY `idx_scope` (`scope`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='邮件退订名单表（幂等锚点：用户×范围唯一）';

-- ------------------------------------------------------------
-- 4. article_publish_events 发布事件 outbox（采集器写、推送 worker 读）
--    采集器在「插入文章的同一个事务」里追加一行本表，
--    worker 轮询 status='pending' 的行 → 聚合成批 → 发信 + 写站内通知。
--    这样：发信失败绝不影响文章入库；采集器重启不丢事件。
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `article_publish_events` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `article_id` BIGINT NOT NULL COMMENT '文章ID（articles.id）',
  `event_type` VARCHAR(20) NOT NULL DEFAULT 'new_content' COMMENT '事件类型：new_content',
  `status` VARCHAR(16) NOT NULL DEFAULT 'pending' COMMENT '状态：pending/processing/done/failed',
  `attempts` INT NOT NULL DEFAULT 0 COMMENT '已尝试次数',
  `last_error` VARCHAR(500) DEFAULT NULL COMMENT '最近一次失败原因',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '最近一次状态变更时间（领取时刻）',
  `processed_at` DATETIME DEFAULT NULL COMMENT '处理完成时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_event` (`article_id`, `event_type`),
  KEY `idx_status_id` (`status`, `id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='文章发布事件 outbox 表（幂等锚点：文章×事件唯一）';

-- ------------------------------------------------------------
-- 1b. article_publish_events.updated_at（幂等补丁）
--     上一版脚本建表时没有这一列，而 worker 要靠它把「僵死的 processing 行」
--     （进程被杀留下的）复位回 pending。CREATE TABLE IF NOT EXISTS 不会给
--     已存在的表补列，所以这里用 information_schema 判定后动态补列。
-- ------------------------------------------------------------
SET @col_exists := (
  SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE()
     AND TABLE_NAME = 'article_publish_events'
     AND COLUMN_NAME = 'updated_at'
);

SET @ddl := IF(@col_exists = 0,
  'ALTER TABLE `article_publish_events` ADD COLUMN `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT ''最近一次状态变更时间（领取时刻）''',
  'DO 0');

PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- ------------------------------------------------------------
-- 校验
-- ------------------------------------------------------------
SELECT 'email_deliveries' AS t, COUNT(*) AS n FROM email_deliveries
UNION ALL SELECT 'article_digest_items', COUNT(*) FROM article_digest_items
UNION ALL SELECT 'email_unsubscribes', COUNT(*) FROM email_unsubscribes
UNION ALL SELECT 'article_publish_events', COUNT(*) FROM article_publish_events;

-- ------------------------------------------------------------
-- 回滚 SQL（按依赖倒序；均为新增表，零存量数据风险）
-- ------------------------------------------------------------
-- DROP TABLE IF EXISTS `article_publish_events`;
-- DROP TABLE IF EXISTS `email_unsubscribes`;
-- DROP TABLE IF EXISTS `article_digest_items`;
-- DROP TABLE IF EXISTS `email_deliveries`;
