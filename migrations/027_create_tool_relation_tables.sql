-- ======================================================
-- AI 热点追踪平台 - 工具模块 P0 · 迁移 027：4 张工具关联表 + 索引
-- 版本: v1.0
-- 日期: 2026-12-22
-- 主题: 单主题「建表」（新表，无存量数据；种子在 030~033）
-- 前置: 026（建议按序执行；本文件仅与既有表做列类型对齐，不建 FK 约束，无硬依赖）
-- 依赖 (列名/类型与 028~033 种子脚本、admin-svc T14 关联编辑一致):
--   profession_tool_relation：profession_id INT / tool_id BIGINT UNSIGNED；UNIQUE(profession_id, tool_id)
--   tool_relations          ：tool_id / related_tool_id BIGINT UNSIGNED；UNIQUE(tool_id, related_tool_id)
--   path_tool_relation      ：path_id INT / chapter_id INT NOT NULL DEFAULT 0 / tool_id BIGINT UNSIGNED；
--                             UNIQUE(path_id, chapter_id, tool_id)
--   article_tool_relation   ：article_id BIGINT / tool_id BIGINT UNSIGNED / source ENUM('ai','manual')；
--                             UNIQUE(article_id, tool_id)
--
-- 说明:
--   1) 列类型照抄原表（仅类型对齐，PRD §7.1：P0 新表不要求 FOREIGN KEY 约束 → 均不建 FK，按逻辑子→父维护）：
--        tools.id            BIGINT UNSIGNED
--        professions.id      INT（signed）
--        learning_paths.id   INT（signed）
--        path_chapters.id    INT（signed）；path_chapters.path_id INT（signed）
--        articles.id         BIGINT（signed）
--   2) 全部显式 ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
--      （避免 MariaDB 11.8 默认 utf8mb4_uca1400_ai_ci 与旧表 JOIN 报 Illegal mix of collations）。
--   3) article_tool_relation.score 取 DECIMAL(4,3) NOT NULL DEFAULT 0.000：
--        4 位总长、3 位小数 → 范围 -9.999..9.999，精确表示 CSV 的 0.400~0.950 以及 1.000（admin 传 score=1 亦可）；
--        不用 FLOAT，避免 0.95 等二进制近似在比较/展示时抖动。
--   4) path_tool_relation.chapter_id：0 = 整条路径级哨兵（不指向任何章节）；非 0 时必须属于同一 path_id（由写入方/后台校验保证）。
--   5) tool_relations：单向存储一条、后台保存时自动写反向行；UNIQUE(tool_id, related_tool_id) 幂等；
--      CHECK (tool_id <> related_tool_id) 禁止自关联（MariaDB 11.8 / MySQL 8 均支持并强制）。
--   6) 索引（供反查/排序）：
--        profession_tool_relation：UNIQUE(profession_id, tool_id) 覆盖职业侧；KEY(tool_id, sort_order) 供工具侧反查
--        article_tool_relation   ：UNIQUE(article_id, tool_id) 覆盖文章侧；KEY(tool_id, article_id) 供工具侧反查
--        path_tool_relation      ：UNIQUE(path_id, chapter_id, tool_id)；KEY(path_id, chapter_id, sort_order) 按路径/章节有序取；
--                                  KEY(tool_id) 工具侧反查；KEY(chapter_id) 章节侧反查
--        tool_relations          ：UNIQUE(tool_id, related_tool_id) 覆盖工具侧；KEY(related_tool_id) 反向反查
--   7) 本文件只新建表，无存量数据修改，无需执行前快照（回滚 = 按序 DROP 4 张新表；先回滚 030~033 种子）。
--   8) 回滚 SQL 见文件末尾注释段。
-- 约定: 不写 USE / 库名限定（由执行方选库）；SET NAMES utf8mb4 + utf8mb4_unicode_ci；CREATE TABLE IF NOT EXISTS 幂等可重复执行。
-- ======================================================

SET NAMES utf8mb4 COLLATE utf8mb4_unicode_ci;

-- ------------------------------------------------------------
-- 1. profession_tool_relation 职业-工具关联
--    「用在哪些场景 / 为什么推荐」；9 个职业详情 recommended_tool_cards、工具详情 related_professions 均读本表
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `profession_tool_relation` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `profession_id` INT NOT NULL COMMENT '职业ID（professions.id）',
  `tool_id` BIGINT UNSIGNED NOT NULL COMMENT '工具ID（tools.id）',
  `scene_label` VARCHAR(100) NOT NULL DEFAULT '' COMMENT '应用场景标签（如：设计出图）',
  `reason` VARCHAR(500) NOT NULL DEFAULT '' COMMENT '推荐理由',
  `sort_order` INT NOT NULL DEFAULT 0 COMMENT '排序（越小越前）',
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_profession_tool` (`profession_id`, `tool_id`),
  KEY `idx_tool_sort` (`tool_id`, `sort_order`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='职业-工具关联表（场景/理由/排序）';

-- ------------------------------------------------------------
-- 2. article_tool_relation 文章-工具关联
--    source='manual'：产品 article_tools.csv 种子 + 后台「确认」后的行；source='ai'：enrich/兜底回填
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `article_tool_relation` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `article_id` BIGINT NOT NULL COMMENT '文章ID（articles.id）',
  `tool_id` BIGINT UNSIGNED NOT NULL COMMENT '工具ID（tools.id）',
  `source` ENUM('ai','manual') NOT NULL DEFAULT 'manual' COMMENT '来源：ai-AI 生成 / manual-人工（含 AI 关联确认后）',
  `score` DECIMAL(4,3) NOT NULL DEFAULT 0.000 COMMENT '相关度置信度（0.000-1.000；DECIMAL(4,3) 范围 -9.999..9.999）',
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_tool` (`article_id`, `tool_id`),
  KEY `idx_tool_article` (`tool_id`, `article_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='文章-工具关联表（AI/人工来源、置信度）';

-- ------------------------------------------------------------
-- 3. path_tool_relation 学习路径/章节-工具关联
--    chapter_id = 0：路径级（整条路径会用到的工具）；chapter_id <> 0：该章节的工具，必须属于 path_id
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `path_tool_relation` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `path_id` INT NOT NULL COMMENT '学习路径ID（learning_paths.id）',
  `chapter_id` INT NOT NULL DEFAULT 0 COMMENT '章节ID（path_chapters.id）；0=整条路径级（哨兵），非 0 时必须属于 path_id',
  `tool_id` BIGINT UNSIGNED NOT NULL COMMENT '工具ID（tools.id）',
  `note` VARCHAR(500) NOT NULL DEFAULT '' COMMENT '推荐说明（如：入门必备 · 通用大模型）',
  `sort_order` INT NOT NULL DEFAULT 0 COMMENT '排序（越小越前）',
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_path_chapter_tool` (`path_id`, `chapter_id`, `tool_id`),
  KEY `idx_path_chapter_sort` (`path_id`, `chapter_id`, `sort_order`),
  KEY `idx_tool` (`tool_id`),
  KEY `idx_chapter` (`chapter_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='学习路径/章节-工具关联表（chapter_id=0 为路径级哨兵）';

-- ------------------------------------------------------------
-- 4. tool_relations 工具-工具关联
--    单向存一条（tool_id → related_tool_id），后台保存时自动写反向行；related_tools 区块只读本表（无同分类回退）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `tool_relations` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键',
  `tool_id` BIGINT UNSIGNED NOT NULL COMMENT '工具ID（tools.id）',
  `related_tool_id` BIGINT UNSIGNED NOT NULL COMMENT '关联工具ID（tools.id）',
  `relation_type` ENUM('alternative','complement','related') NOT NULL DEFAULT 'related' COMMENT '关系类型：alternative-同类替代 / complement-搭配使用 / related-相关',
  `note` VARCHAR(500) NOT NULL DEFAULT '' COMMENT '关联说明（中性双向句）',
  `sort_order` INT NOT NULL DEFAULT 0 COMMENT '排序（越小越前）',
  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_tool_related` (`tool_id`, `related_tool_id`),
  KEY `idx_related_tool` (`related_tool_id`),
  CONSTRAINT `chk_tool_relations_not_self` CHECK (`tool_id` <> `related_tool_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='工具-工具关联表（同类替代/搭配使用/相关）';

-- ------------------------------------------------------------
-- 5. 校验（在目标库执行）
-- ------------------------------------------------------------
-- 期望 4
SELECT 'P0 关联表数量(期望4)' AS metric, COUNT(*) AS value
  FROM information_schema.TABLES
 WHERE TABLE_SCHEMA = DATABASE()
   AND TABLE_NAME IN ('profession_tool_relation', 'article_tool_relation', 'path_tool_relation', 'tool_relations');

-- 期望：每张表 1 个 PRIMARY + 1 个 uk_* + 其余 idx_*（见下方结果逐表核对）
SELECT TABLE_NAME, INDEX_NAME,
       GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX) AS index_columns,
       IF(NON_UNIQUE = 0, 'UNIQUE', 'INDEX') AS index_kind
  FROM information_schema.STATISTICS
 WHERE TABLE_SCHEMA = DATABASE()
   AND TABLE_NAME IN ('profession_tool_relation', 'article_tool_relation', 'path_tool_relation', 'tool_relations')
 GROUP BY TABLE_NAME, INDEX_NAME, NON_UNIQUE
 ORDER BY TABLE_NAME, INDEX_NAME;

-- 期望：4 张表均为 InnoDB + utf8mb4_unicode_ci
SELECT TABLE_NAME, ENGINE, TABLE_COLLATION
  FROM information_schema.TABLES
 WHERE TABLE_SCHEMA = DATABASE()
   AND TABLE_NAME IN ('profession_tool_relation', 'article_tool_relation', 'path_tool_relation', 'tool_relations')
 ORDER BY TABLE_NAME;

-- ------------------------------------------------------------
-- 回滚 SQL（默认注释；先回滚 033 -> 032 -> 031 -> 030 的种子行）
-- ------------------------------------------------------------
-- DROP TABLE IF EXISTS `tool_relations`;
-- DROP TABLE IF EXISTS `path_tool_relation`;
-- DROP TABLE IF EXISTS `article_tool_relation`;
-- DROP TABLE IF EXISTS `profession_tool_relation`;
