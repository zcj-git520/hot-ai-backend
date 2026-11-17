#!/usr/bin/env bash
# 部署验收检查
set -uo pipefail

echo "══════════ 1. systemd 服务状态 ══════════"
for s in aihot-frontend aihot-gateway aihot-content aihot-profession \
         aihot-learning-path aihot-tools aihot-admin aihot-recruit \
         aihot-course-import aihot-agent aihot-crawler miniflux \
         redis-server postgresql mariadb nginx; do
  printf "  %-26s %s\n" "$s" "$(systemctl is-active "$s" 2>/dev/null)"
done

echo
echo "══════════ 2. 监听端口 ══════════"
ss -lntp 2>/dev/null | grep -E ":(80|3000|8000|8001|8002|8003|8004|8005|8006|8007|8008|8080|3306|6379|5432)\b" \
  | awk '{printf "  %-46s %s\n", $4, $6}'

echo
echo "══════════ 3. 经 nginx 的 HTTP 接口 ══════════"
check() {
  local path="$1"
  local code
  code=$(timeout 20 curl -sS -o /tmp/v.json -w "%{http_code}" "http://127.0.0.1${path}" 2>/dev/null)
  printf "  %-30s %s  %s\n" "$path" "$code" "$(head -c 70 /tmp/v.json 2>/dev/null | tr -d '\n')"
}
check /health
check /api/articles
check /api/professions
check /api/tools
check /api/learning-paths
check /api/recruit/jobs
check /api/ai/health

echo
echo "  -- AI 模块实际调用 --"
printf "  %-30s " "/api/ai/translate"
timeout 120 curl -sS -m 120 -o /tmp/t.json -w "%{http_code}" -X POST \
  http://127.0.0.1/api/ai/translate -H "Content-Type: application/json" \
  -d '{"content":"Hello world"}' 2>/dev/null
printf "  %s\n" "$(head -c 80 /tmp/t.json | tr -d '\n')"

echo
echo "══════════ 4. 数据库 ══════════"
sudo -n mysql hot_ai -N -e "
SELECT CONCAT('  articles            = ', COUNT(*)) FROM articles
UNION ALL SELECT CONCAT('  crawler_sources     = ', COUNT(*)) FROM crawler_sources
UNION ALL SELECT CONCAT('  crawler_fetch_logs  = ', COUNT(*)) FROM crawler_fetch_logs
UNION ALL SELECT CONCAT('  tools               = ', COUNT(*)) FROM tools
UNION ALL SELECT CONCAT('  professions         = ', COUNT(*)) FROM professions
UNION ALL SELECT CONCAT('  learning_paths      = ', COUNT(*)) FROM learning_paths
UNION ALL SELECT CONCAT('  users               = ', COUNT(*)) FROM users;" 2>&1

echo
echo "══════════ 5. Miniflux 订阅源 ══════════"
if [ -f /home/ubuntu/deploy/miniflux_api_key.txt ]; then
  KEY="$(cat /home/ubuntu/deploy/miniflux_api_key.txt)"
  timeout 20 curl -sS -H "X-Auth-Token: $KEY" http://127.0.0.1:8080/v1/feeds 2>/dev/null \
    | python3 -c "
import json,sys
try:
    data=json.load(sys.stdin)
except Exception:
    print('  无法读取订阅源列表'); sys.exit()
print('  订阅源数量:', len(data))
for f in data[:30]:
    print(f\"    [{f['id']:>3}] {f['title'][:40]:<40} {f['feed_url']}\")
" 2>/dev/null
else
  echo "  Miniflux API Key 文件不存在"
fi

echo
echo "══════════ 6. 采集模块最近日志 ══════════"
tail -20 /home/ubuntu/aihot/server/crawler/logs/crawler.log 2>/dev/null \
  | python3 -c "
import sys, json
for line in sys.stdin:
    line=line.strip()
    if not line: continue
    try:
        d=json.loads(line)
        print('  ', d.get('content', line)[:150])
    except Exception:
        print('  ', line[:150])
" 2>/dev/null

echo
echo "══════════ 7. 磁盘与内存 ══════════"
df -h / | tail -1
free -h | head -2 | tail -1
