#!/usr/bin/env bash
# 部署 AI 模块（hot-ai-agent）：源码 + Python 3.12 虚拟环境 + 依赖 + 生产配置
set -euo pipefail

AGENT=/home/ubuntu/aihot/agent
DEPLOY=/home/ubuntu/deploy
UV_BIN=/home/ubuntu/.local/bin/uv

echo "==> 解压 AI 模块源码"
mkdir -p "$AGENT"
tar -xzf "$DEPLOY/agent-src.tar.gz" -C "$DEPLOY"
cp -a "$DEPLOY/src" "$AGENT/"
cp -a "$DEPLOY/requirements.txt" "$AGENT/"
mkdir -p "$AGENT/logs"
ls "$AGENT"

echo "==> 安装 uv（用于拉取独立 Python 3.12 + 快速装依赖）"
if [ ! -x "$UV_BIN" ]; then
  curl -LsSf https://astral.sh/uv/install.sh | env UV_INSTALL_DIR=/home/ubuntu/.local/bin sh
fi
"$UV_BIN" --version

echo "==> 创建 Python 3.12 虚拟环境"
# 服务器系统自带的是 Python 3.14，langchain/chromadb 等生态在 3.14 上 wheel 覆盖不全，
# 这里用 uv 拉一个独立的 CPython 3.12 解释器。
rm -rf "$AGENT/venv"
"$UV_BIN" venv --python 3.12 "$AGENT/venv"
"$AGENT/venv/bin/python" --version

echo "==> 安装依赖"
cd "$AGENT"
# 服务器到 pypi.org 只有 ~46KB/s，走阿里云镜像（实测 ~2.2MB/s）
export UV_DEFAULT_INDEX="https://mirrors.aliyun.com/pypi/simple/"
export UV_INDEX_URL="https://mirrors.aliyun.com/pypi/simple/"
VIRTUAL_ENV="$AGENT/venv" "$UV_BIN" pip install -r requirements.txt

echo "==> 安装生产配置"
install -m 0644 "$DEPLOY/agent-config.yml" "$AGENT/src/conf/config.yml"

echo "==> 校验：应用能否正常导入"
cd "$AGENT"
PYTHONPATH="$AGENT" "$AGENT/venv/bin/python" -c "
from src.config.settings import settings
from src.api.routes import router
print('models:', list(settings.models.keys()))
print('default model:', settings.default_model)
print('app:', settings.app_host, settings.app_port, 'debug=', settings.debug)
print('redis:', settings.redis_host, settings.redis_port, 'enabled=', settings.redis_enabled)
print('routes:', [r.path for r in router.routes])
"

echo "==> AI 模块环境准备完成"
