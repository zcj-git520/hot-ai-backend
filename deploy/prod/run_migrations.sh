#!/usr/bin/env bash
# 按顺序应用数据库迁移（hot_ai 库为空库，全量建表 + 种子数据）
set -euo pipefail

DB=hot_ai
WORK=/home/ubuntu/deploy

echo "==> 解压迁移脚本"
rm -rf "$WORK/migrations"
tar -xzf "$WORK/migrations.tar.gz" -C "$WORK"

echo "==> 数据库版本"
sudo -n mysql -e "SELECT VERSION();"

run() {
  local f="$WORK/migrations/$1"
  echo "--- $1"
  sudo -n mysql --default-character-set=utf8mb4 "$DB" < "$f"
}

# 注意：010_seed_member_role.sql 会因 roles 表无 updated_at 列而报错，
# 这里使用修正版 010b_seed_member_role_only.sql（仅插入 member 角色）。
# 注意：008_create_tools_tables.sql 中 prompt_templates 外键引用了后创建的
# prompt_template_categories，errno 150 失败，这里使用修正版 008b（已调整建表顺序）。
START="${1:-001_create_tables.sql}"
FILES="
001_create_tables.sql
001_init_user_management.sql
002_crawler_sources.sql
002_seed_article_data.sql
003_create_professions.sql
004_seed_profession_data.sql
005_create_learning_paths.sql
006_seed_learning_path_data.sql
007_expand_chapter_content.sql
008b_create_tools_tables.sql
009_add_access_level.sql
009_seed_tools_data.sql
009b_fix_tools_popularity.sql
010_add_article_translation_fields.sql
010b_seed_member_role_only.sql
011_fix_article_charset.sql
012_add_review_status.sql
013_add_article_rejection_reason.sql
013b_add_tool_review_fields.sql
014_add_tool_is_online.sql
015_create_user_management_logs.sql
016_default_member_only.sql
017_add_recruit_metrics.sql
018_create_recruit_tables.sql
018b_add_recruit_missing_columns.sql
019_seed_recruit_keywords.sql
020_seed_recruit_config.sql
020b_publish_seeded_tools.sql
021_add_course_import_fields.sql
"

started=0
for f in $FILES; do
  if [ "$started" -eq 0 ]; then
    [ "$f" = "$START" ] && started=1 || continue
  fi
  run "$f"
done

echo "==> 迁移完成，表清单："
sudo -n mysql "$DB" -e "SHOW TABLES;"
echo "==> 数据统计："
sudo -n mysql "$DB" -e "
SELECT 'articles' AS t, COUNT(*) AS n FROM articles
UNION ALL SELECT 'categories', COUNT(*) FROM categories
UNION ALL SELECT 'crawler_sources', COUNT(*) FROM crawler_sources
UNION ALL SELECT 'professions', COUNT(*) FROM professions
UNION ALL SELECT 'tools', COUNT(*) FROM tools
UNION ALL SELECT 'learning_paths', COUNT(*) FROM learning_paths
UNION ALL SELECT 'users', COUNT(*) FROM users
UNION ALL SELECT 'roles', COUNT(*) FROM roles;"
