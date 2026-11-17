# 生产环境部署脚本（1.15.230.107）

本目录是 AI 热点追踪平台生产机的部署/运维脚本。目标机是 Ubuntu 26.04，
目录布局 `/home/ubuntu/aihot/{fronten,server,agent}`，全部服务用 systemd 管理
（`aihot-*.service`），外部访问一律经 nginx（80），后端端口由 iptables 封在公网之外。

## 执行顺序

脚本都已上传到服务器的 `/home/ubuntu/deploy/`，按下面的顺序跑：

```bash
# 0. 基础设施：Redis（缓存）+ PostgreSQL（Miniflux 用）
sudo apt-get install -y redis-server postgresql

# 1. 数据库：空库全量建表 + 种子数据
bash /home/ubuntu/deploy/run_migrations.sh          # 可传起始文件名续跑，如 018b_xxx.sql

# 2. systemd 单元 + 目录 + 采集二进制
bash /home/ubuntu/deploy/setup_services.sh

# 3. AI 模块：源码 + Python 3.12 venv + 依赖 + 生产配置
bash /home/ubuntu/deploy/setup_agent.sh

# 4. RSS 源：本机 Miniflux（PostgreSQL 后端）
bash /home/ubuntu/deploy/setup_miniflux.sh
bash /home/ubuntu/deploy/setup_feeds.sh

# 5. nginx：给 AI 模块加 /api/ai/ 反代
sudo python3 /home/ubuntu/deploy/setup_nginx.py

# 6. 管理员账号（注册接口要邮箱验证码，直接写库）
bash /home/ubuntu/deploy/bootstrap_admin.sh

# 7. 验收
bash /home/ubuntu/deploy/verify_deploy.sh
```

## 各脚本说明

| 脚本 | 作用 | 备注 |
|---|---|---|
| `run_migrations.sh` | 按序执行 `migrations/` 下的 SQL | 接受起始文件名参数续跑；种子脚本**不幂等**（显式主键 INSERT），不要从头重跑 |
| `setup_services.sh` | 建目录、写 11 个 systemd 单元、装采集二进制 | 会顺带修正 recruit 服务里指向旧服务器的日志绝对路径 |
| `setup_agent.sh` | AI 模块源码 + uv 拉 CPython 3.12 + venv + 依赖 | 系统自带 Python 3.14，langchain/chromadb 生态 wheel 覆盖不全，所以单独装 3.12 |
| `setup_miniflux.sh` | 本机 Miniflux 2.3.5 + PostgreSQL 库 | GitHub release 直连很慢，脚本按 ghfast.top → ghproxy.net → github 顺序重试 |
| `setup_feeds.sh` | 往 Miniflux 批量加 RSS 源 | 脚本里留了从这台机器实测不可用的源清单，别重复踩 |
| `setup_nginx.py` | 加 `ai_agent_backend` upstream 与 `/api/ai/` location | 自动备份原配置，`nginx -t` 通过才 reload |
| `bootstrap_admin.sh` | 建管理员（bcrypt cost=10，与 Go 侧一致） | 默认邮箱 admin@hotai.local，密码随机生成 |
| `check_schema.py` | 比对 Go 模型与线上表结构，找出缺列 | 用法 `check_schema.py <go 源码根目录> hot_ai` |
| `fix_tag_names.py` | 修复被逗号粘连的标签 | AI 关键词解析修复前遗留的数据 |
| `verify_deploy.sh` | 一键验收（服务/端口/API/数据库/订阅源/日志） | |

## 关键路径与端口

- AI Agent：`/home/ubuntu/aihot/agent/`，`127.0.0.1:8005`，经 nginx 暴露为 `/api/ai/*`
- 采集服务：`/home/ubuntu/aihot/server/crawler/`，`crawler_server -f etc/crawler-svc.yaml`
- 采集配置里 `AIServer.BaseURL` 指向 `http://127.0.0.1:8005`（同机 AI 模块）
- `Miniflux.BaseURL` 指向 `http://127.0.0.1:8080`

## 已知事项

- **付费墙未启用**：各内容服务的 YAML 里没有 `Paywall.Enabled`，默认 false，
  游客能读到 `access_level=2`（会员专享）的完整正文。旧服务器的配置里本来也没有这一项，
  不是新部署引入的。要开启就在 content/learning-path/profession/tool 四个服务的
  YAML 里加 `Paywall: { Enabled: true }` 后重启。
- **LLM 速率限制**：采集模块一轮会连打上百次请求，会触发智谱 GLM 的 429。
  AI 模块已加限速（`LLM_MIN_INTERVAL`，默认 1 秒）+ 429 指数退避重试
  （`LLM_MAX_RETRIES`，默认 4 次），可在 `aihot-agent.service` 里调。
- **内容翻译会消耗 GLM 配额**：非中文文章每篇要 3 次调用（标题/摘要/正文）；
  中文内容本地判定后原样返回，不消耗调用。
