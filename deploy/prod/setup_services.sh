#!/usr/bin/env bash
# AI 热点追踪平台 —— AI 模块 / 采集模块 / 后端微服务 systemd 单元部署脚本
set -euo pipefail

ROOT=/home/ubuntu/aihot
SRV="$ROOT/server"
AGENT="$ROOT/agent"
DEPLOY=/home/ubuntu/deploy

echo "==> 创建目录"
mkdir -p "$AGENT" "$AGENT/logs"
mkdir -p "$SRV/crawler/etc" "$SRV/crawler/logs"
for d in auth content profession learning-path tools admin recruit course-import; do
  mkdir -p "$SRV/$d/logs"
done

echo "==> 安装采集模块二进制"
install -m 0755 "$DEPLOY/crawler_server" "$SRV/crawler/crawler_server"
sha256sum "$SRV/crawler/crawler_server"

echo "==> 修正 recruit 服务残留的旧服务器日志路径"
sed -i 's#Path: /aihot/server/recruit/logs#Path: /home/ubuntu/aihot/server/recruit/logs#' \
  "$SRV/recruit/etc/recruit-svc.yaml"
grep -n "Path:" "$SRV/recruit/etc/recruit-svc.yaml" || true

# 把 heredoc 内容写入临时文件，再用 sudo install 落到 /etc
install_unit() {
  local src="$1" dest="$2"
  sudo -n install -m 0644 "$src" "$dest"
  rm -f "$src"
}

write_unit() {
  # $1=单元名 $2=目录 $3=二进制 $4=配置文件 $5=描述
  local tmp
  tmp="$(mktemp)"
  cat > "$tmp" <<UNITEOF
[Unit]
Description=$5
After=network-online.target mariadb.service
Wants=network-online.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=$SRV/$2
ExecStart=$SRV/$2/$3 -f etc/$4
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStopSec=30
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
UNITEOF
  install_unit "$tmp" "/etc/systemd/system/$1.service"
  echo "    写入 /etc/systemd/system/$1.service"
}

echo "==> 生成后端微服务 systemd 单元"
write_unit aihot-gateway        auth           auth_server           gateway.yaml            "AIHot Gateway (API 网关)"
write_unit aihot-content        content        content_server        content-svc.yaml        "AIHot Content Service (文章内容)"
write_unit aihot-profession     profession     profession-svc_server profession-svc.yaml     "AIHot Profession Service (职业分析)"
write_unit aihot-learning-path  learning-path  learning_path_server  learning-path-svc.yaml  "AIHot Learning Path Service (学习路径)"
write_unit aihot-tools          tools          tools_server          tool-svc.yaml           "AIHot Tool Service (工具库)"
write_unit aihot-admin          admin          admin_server          admin-svc.yaml          "AIHot Admin Service (管理后台)"
write_unit aihot-recruit        recruit        recruit_server        recruit-svc.yaml        "AIHot Recruit Service (招聘)"
write_unit aihot-course-import  course-import  course-import_server  course-import-svc.yaml  "AIHot Course Import Service (课程导入)"

echo "==> 生成采集模块 systemd 单元"
TMP="$(mktemp)"
cat > "$TMP" <<UNITEOF
[Unit]
Description=AIHot Crawler Service (采集模块)
After=network-online.target mariadb.service aihot-agent.service
Wants=network-online.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=$SRV/crawler
ExecStart=$SRV/crawler/crawler_server -f etc/crawler-svc.yaml
Restart=always
RestartSec=10
KillSignal=SIGTERM
TimeoutStopSec=30
NoNewPrivileges=true
PrivateTmp=true
StandardOutput=append:$SRV/crawler/logs/crawler.log
StandardError=append:$SRV/crawler/logs/crawler.log

[Install]
WantedBy=multi-user.target
UNITEOF
install_unit "$TMP" /etc/systemd/system/aihot-crawler.service

echo "==> 生成 AI 模块 systemd 单元"
TMP="$(mktemp)"
cat > "$TMP" <<UNITEOF
[Unit]
Description=AIHot AI Agent (FastAPI 智能体)
After=network-online.target redis-server.service
Wants=network-online.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=$AGENT
Environment=PYTHONPATH=$AGENT
Environment=PYTHONUNBUFFERED=1
# LLM 限速参数：采集模块一轮会连打上百次请求，触发供应商 429 速率限制
Environment=LLM_MIN_INTERVAL=1.0
Environment=LLM_MAX_RETRIES=4
Environment=LLM_RETRY_BASE_DELAY=3.0
ExecStart=$AGENT/venv/bin/python src/main.py
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStopSec=30
NoNewPrivileges=true
PrivateTmp=true
StandardOutput=append:$AGENT/logs/agent.log
StandardError=append:$AGENT/logs/agent.log

[Install]
WantedBy=multi-user.target
UNITEOF
install_unit "$TMP" /etc/systemd/system/aihot-agent.service

echo "==> logrotate（采集日志增长很快，历史上单文件曾达 1.4G）"
TMP="$(mktemp)"
cat > "$TMP" <<'LOGEOF'
/home/ubuntu/aihot/server/crawler/logs/*.log {
    daily
    rotate 7
    size 100M
    compress
    delaycompress
    missingok
    notifempty
    copytruncate
}
LOGEOF
install_unit "$TMP" /etc/logrotate.d/aihot-crawler

echo "==> systemctl daemon-reload"
sudo -n systemctl daemon-reload

echo "==> 已生成的单元："
ls -1 /etc/systemd/system/aihot-*.service /etc/systemd/system/miniflux.service 2>/dev/null
echo "==> 完成。"
