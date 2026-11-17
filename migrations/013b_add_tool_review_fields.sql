-- 013b_add_tool_review_fields.sql
-- tools 表缺失"审核相关字段"。
-- Go 模型 models.Tool（internal/models/tool.go:48-52）定义了这些字段，
-- admin-svc 的工具审核接口（apps/admin-svc/handler/tool_review_handler.go）
-- 也在读写它们，但仓库里没有任何迁移脚本创建过这些列：
--   - review_status    审核状态：pending / rejected / approved / revision_requested
--   - submitted_at     提交时间（列表按此字段倒序）
--   - submitted_by     提交人
--   - revision_reason  退回原因
-- 012_add_review_status.sql 只给 learning_paths 加了 review_status，没有管 tools。
-- 没有这些列时 014_add_tool_is_online.sql 的 "AFTER review_status" 会报 errno 150。
--
-- 说明：submitted_by / revision_reason 设为 NOT NULL DEFAULT ''，因为 Go 模型里
-- 这两个字段是 string（非指针），GORM 把 NULL 扫进 string 会报错。

ALTER TABLE `tools`
  ADD COLUMN IF NOT EXISTS `review_status`   VARCHAR(20)  NOT NULL DEFAULT 'approved' COMMENT '审核状态: pending/rejected/approved/revision_requested' AFTER `status`,
  ADD COLUMN IF NOT EXISTS `submitted_at`    DATETIME     NULL DEFAULT NULL              COMMENT '提交时间' AFTER `review_status`,
  ADD COLUMN IF NOT EXISTS `submitted_by`    VARCHAR(100) NOT NULL DEFAULT ''             COMMENT '提交人' AFTER `submitted_at`,
  ADD COLUMN IF NOT EXISTS `revision_reason` VARCHAR(500) NOT NULL DEFAULT ''             COMMENT '退回原因' AFTER `submitted_by`;
