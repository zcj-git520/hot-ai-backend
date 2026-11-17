-- 009b_fix_tools_popularity.sql
-- 修正版 —— 009_seed_tools_data.sql 末尾的 popularity 统计语句引用了
-- tool_reviews.likes，但 tool_reviews 表没有 likes 列（只有 rating / ease_of_use
-- / effectiveness / value_for_money 等评分列），执行时报错：
--   ERROR 1054 (42S22): Unknown column 'likes' in 'SELECT'
-- 这里用 rating 代替 likes，其余公式不变。该语句是"模拟数据统计（可选）"，
-- 单独拆出来是因为 009 的 INSERT 均为显式主键、不可重复执行。

UPDATE tools
SET popularity = view_count * 0.6
              + review_count * 0.3
              + (SELECT COALESCE(SUM(tr.rating), 0)
                 FROM tool_reviews tr
                 WHERE tr.tool_id = tools.id) * 0.1
WHERE id BETWEEN 1 AND 20;
