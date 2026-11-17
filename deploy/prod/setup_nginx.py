#!/usr/bin/env python3
"""为 AI 模块（FastAPI 智能体）添加 nginx 反向代理配置。

按项目规：所有外部访问一律经 nginx 代理，不直连后端服务端口。
  /api/ai/health  ->  http://127.0.0.1:8005/health
  /api/ai/<x>     ->  http://127.0.0.1:8005/api/<x>
"""
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone

NGINX_CONF = "/etc/nginx/nginx.conf"
SITE_CONF = "/etc/nginx/conf.d/hotai.conf"

UPSTREAM = """
    upstream ai_agent_backend {
        server 127.0.0.1:8005;
        keepalive 32;
    }
"""

LOCATIONS = """
    # ===== AI 模块 (FastAPI 智能体) =====
    # 外部一律经 nginx 访问 AI 服务，禁止直连 8005 端口
    location = /api/ai {
        return 301 /api/ai/;
    }

    location = /api/ai/health {
        proxy_pass http://ai_agent_backend/health;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_connect_timeout 30s;
        proxy_read_timeout 120s;
    }

    location /api/ai/ {
        proxy_pass http://ai_agent_backend/api/;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # 大模型调用耗时较长，超时放宽
        proxy_connect_timeout 30s;
        proxy_send_timeout 180s;
        proxy_read_timeout 180s;

        if ($request_method = 'OPTIONS') {
            return 204;
        }
    }
"""


def backup(path: str) -> None:
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d_%H%M%S")
    shutil.copy2(path, f"{path}.bak.{stamp}")
    print(f"  备份 {path} -> {path}.bak.{stamp}")


def patch_nginx_conf() -> None:
    text = open(NGINX_CONF, encoding="utf-8").read()
    if "ai_agent_backend" in text:
        print("  nginx.conf 已含 ai_agent_backend，跳过")
        return
    backup(NGINX_CONF)
    marker = re.search(
        r"(    upstream course_import_svc_backend \{[^}]*\}\n)", text
    )
    if not marker:
        sys.exit("  找不到 course_import_svc_backend upstream，终止")
    text = text[: marker.end()] + UPSTREAM + text[marker.end() :]
    open(NGINX_CONF, "w", encoding="utf-8").write(text)
    print("  nginx.conf: 已添加 ai_agent_backend upstream")


def patch_site_conf() -> None:
    text = open(SITE_CONF, encoding="utf-8").read()
    if "ai_agent_backend" in text:
        print("  hotai.conf 已含 ai_agent_backend，跳过")
        return
    backup(SITE_CONF)
    # 插到前端 location / 之前，避免被前端兜底路由吃掉
    marker = re.search(r"\n    location / \{", text)
    if not marker:
        sys.exit("  找不到前端 location /，终止")
    text = text[: marker.start()] + "\n" + LOCATIONS + text[marker.start() :]
    open(SITE_CONF, "w", encoding="utf-8").write(text)
    print("  hotai.conf: 已添加 /api/ai/ 代理")


def main() -> None:
    print("==> 写入 nginx 配置")
    patch_nginx_conf()
    patch_site_conf()

    print("==> nginx -t")
    res = subprocess.run(
        ["nginx", "-t"], capture_output=True, text=True, check=False
    )
    print(res.stdout.strip())
    if res.returncode != 0:
        print(res.stderr.strip())
        sys.exit("  nginx 配置校验失败，已回滚请检查备份文件")

    print("==> reload nginx")
    subprocess.run(["systemctl", "reload", "nginx"], check=True)
    print("==> 完成")


if __name__ == "__main__":
    main()
