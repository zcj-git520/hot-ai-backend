#!/usr/bin/env bash
# 本机部署 Miniflux（RSS 源），供采集模块使用
set -euo pipefail

MINIFLUX_VERSION=2.3.5
BIN=/usr/local/bin/miniflux
CONF=/etc/miniflux.conf
DB_NAME=miniflux
DB_USER=miniflux
DB_PASS=miniflux

echo "==> 下载 Miniflux ${MINIFLUX_VERSION}"
cd /tmp
# GitHub release 直连（objects.githubusercontent.com）从国内机器极慢/TLS 中断。
# 实测：github 直连 ~46KB/s，ghproxy.net ~18KB/s，ghfast.top ~2.3MB/s。
REL="miniflux/v2/releases/download/${MINIFLUX_VERSION}/miniflux-linux-amd64"
SHA="miniflux/v2/releases/download/${MINIFLUX_VERSION}/miniflux-linux-amd64.sha256"
download() {
  local path="$1" out="$2" ok=0
  for base in "https://ghfast.top/https://github.com" \
              "https://ghproxy.net/https://github.com" \
              "https://github.com"; do
    echo "    尝试 $base/$path"
    if curl -fsSL --retry 3 --retry-delay 2 --retry-all-errors --connect-timeout 20 \
         --max-time 600 -o "$out" "${base}/${path}"; then
      ok=1; break
    fi
  done
  [ "$ok" = 1 ]
}
download "$SHA" miniflux.sha256 || { echo "下载 sha256 失败"; exit 1; }
download "$REL" miniflux-linux-amd64 || { echo "下载二进制失败"; exit 1; }
# 官方 .sha256 里记录的文件名就是 miniflux-linux-amd64，直接用它校验
cat miniflux.sha256 | sha256sum -c -
sudo -n install -m 0755 miniflux-linux-amd64 "$BIN"
rm -f miniflux-linux-amd64 miniflux.sha256
"$BIN" -version

echo "==> 创建 miniflux 系统用户"
id -u miniflux >/dev/null 2>&1 || sudo -n useradd --system --no-create-home --shell /usr/sbin/nologin miniflux
sudo -n install -d -o miniflux -g miniflux /var/lib/miniflux

echo "==> 创建 PostgreSQL 库与用户"
sudo -n -u postgres psql -tAc "SELECT 1 FROM pg_roles WHERE rolname='${DB_USER}'" | grep -q 1 || \
  sudo -n -u postgres psql -c "CREATE ROLE ${DB_USER} LOGIN PASSWORD '${DB_PASS}';"
sudo -n -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='${DB_NAME}'" | grep -q 1 || \
  sudo -n -u postgres psql -c "CREATE DATABASE ${DB_NAME} OWNER ${DB_USER};"

echo "==> 写入 Miniflux 配置"
ADMIN_PASS="$(head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20)"
TMP_CONF="$(mktemp)"
cat > "$TMP_CONF" <<EOF
DATABASE_URL=postgres://${DB_USER}:${DB_PASS}@127.0.0.1:5432/${DB_NAME}?sslmode=disable
LISTEN_ADDR=127.0.0.1:8080
BASE_URL=http://127.0.0.1:8080/
RUN_MIGRATIONS=1
CREATE_ADMIN=1
ADMIN_USERNAME=admin
ADMIN_PASSWORD=${ADMIN_PASS}
HTTPS=false
POLLING_SCHEDULER=round_robin
POLLING_FREQUENCY=30
POLLING_BATCH_SIZE=100
CLEANUP_ARCHIVE_ENABLED=1
CLEANUP_ARCHIVE_RETENTION_DAYS=90
CLEANUP_ARCHIVE_KEEP_MISSING=0
EOF
sudo -n install -m 0600 -o miniflux -g miniflux "$TMP_CONF" "$CONF"
rm -f "$TMP_CONF"

# 配置是 0600 miniflux，ubuntu 读不了，用 sudo 读出来拼成 env
miniflux_env() {
  sudo -n cat "$CONF" | grep -v '^#' | grep -v '^[[:space:]]*$' | xargs -d '\n'
}

echo "==> 运行数据库迁移 + 创建管理员"
sudo -n -u miniflux env $(miniflux_env) "$BIN" -migrate 2>&1 | tail -3 || true
sudo -n -u miniflux env $(miniflux_env) "$BIN" -create-admin 2>&1 | tail -3 || true

echo "==> systemd 单元"
TMP_UNIT="$(mktemp)"
cat > "$TMP_UNIT" <<'EOF'
[Unit]
Description=Miniflux RSS 订阅服务
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
Type=simple
User=miniflux
Group=miniflux
EnvironmentFile=/etc/miniflux.conf
ExecStart=/usr/local/bin/miniflux
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStopSec=30
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
sudo -n install -m 0644 "$TMP_UNIT" /etc/systemd/system/miniflux.service
rm -f "$TMP_UNIT"
sudo -n systemctl daemon-reload
sudo -n systemctl enable --now miniflux
sleep 5
echo "miniflux 服务状态: $(systemctl is-active miniflux)"

echo "==> 生成 API Key"
# Miniflux 2.3.5 没有 -api-key 子命令（CLI 里不存在），而且 api_keys.token
# 存的是明文（不是 sha256），所以直接写库。
API_KEY="$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' 
')"
sudo -n -u postgres psql -d miniflux -v ON_ERROR_STOP=1 -c   "INSERT INTO api_keys (user_id, token, description) VALUES (1, '$API_KEY', 'crawler') ON CONFLICT (user_id, description) DO UPDATE SET token = EXCLUDED.token;" >/dev/null
echo "$API_KEY" > /home/ubuntu/deploy/miniflux_api_key.txt
chmod 0600 /home/ubuntu/deploy/miniflux_api_key.txt
echo "ADMIN_PASSWORD=$ADMIN_PASS" > /home/ubuntu/deploy/miniflux_admin.txt
chmod 0600 /home/ubuntu/deploy/miniflux_admin.txt
echo "API Key 已写入 /home/ubuntu/deploy/miniflux_api_key.txt"

echo "==> 健康检查"
curl -sS -m 10 -o /dev/null -w "miniflux_root=%{http_code}\n" http://127.0.0.1:8080/
