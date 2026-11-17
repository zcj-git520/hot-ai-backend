-- 018b_add_recruit_missing_columns.sql
-- recruit_raw_jobs 表缺少 Go 代码需要的字段：
--   1) salary_currency —— internal/recruit/repository/repository.go:270 的列表查询
--      直接 SELECT r.salary_currency，执行时报错：
--        ERROR 1054 (42S22): Unknown column 'r.salary_currency' in 'SELECT'
--      RawJob 插入模型（internal/recruit/types.go:29）同样带该字段。
--   2) platform 枚举少了 jobicy / remotive 两个值 —— Go 侧 gorm tag 声明的是
--      enum('boss','zhilian','liepin','jobicy','remotive')，
--      而 018 建表时只写了前三个，采集这两个平台时会被截断报错 1265。

ALTER TABLE `recruit_raw_jobs`
  ADD COLUMN IF NOT EXISTS `salary_currency` VARCHAR(16) DEFAULT NULL COMMENT '薪资币种，如 CNY/USD' AFTER `salary_max`;

ALTER TABLE `recruit_raw_jobs`
  MODIFY COLUMN `platform` ENUM('boss','zhilian','liepin','jobicy','remotive') NOT NULL COMMENT '招聘平台';
