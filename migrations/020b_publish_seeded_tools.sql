-- 020b_publish_seeded_tools.sql
-- 工具库列表查询（internal/repository/tool_repository.go:51）过滤条件是
--   status = 1 AND is_online = 1
-- 但 014_add_tool_is_online.sql 给 is_online 的默认值是 0（未上线），
-- 009_seed_tools_data.sql 插入的 20 个种子工具没有显式给 is_online，
-- 于是全部落在 is_online = 0 上，/api/tools 永远返回空列表。
-- 种子数据代表已发布内容，这里统一置为已上线。

UPDATE `tools`
SET `is_online` = 1
WHERE `is_online` = 0
  AND `status` = 1
  AND `created_by` = 'system';
