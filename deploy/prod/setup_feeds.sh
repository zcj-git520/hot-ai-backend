#!/usr/bin/env bash
# 把 RSS 订阅源加入本机 Miniflux（采集模块通过 Miniflux 拉取 RSS 文章）
set -uo pipefail

DEPLOY=/home/ubuntu/deploy
API_KEY_FILE="$DEPLOY/miniflux_api_key.txt"
BASE=http://127.0.0.1:8080

[ -f "$API_KEY_FILE" ] || { echo "找不到 API Key 文件: $API_KEY_FILE"; exit 1; }
API_KEY="$(cat "$API_KEY_FILE")"

# 候选订阅源：优先取仓库 002_crawler_sources.sql 里标记为 rss 的站点，
# 再补上几个国内 AI 媒体，凑成一份覆盖面合理的初始订阅清单。
FEEDS=(
  "https://openai.com/news/rss.xml"
  "https://ai.googleblog.com/feeds/posts/default"
  "https://deepmind.google/blog/rss.xml"
  "https://huggingface.co/blog/feed.xml"
  "https://www.anthropic.com/news/rss.xml"
  "https://allenai.org/blog/rss.xml"
  "https://bair.berkeley.edu/blog/feed.xml"
  "https://hai.stanford.edu/news/rss.xml"
  "https://www.ml.cmu.edu/news/news.rss"
  "https://www.jiqizhixin.com/rss"
  "https://www.qbitai.com/feed"
  "https://www.newsmartbasic.com/feed"
  "https://www.leiphone.com/feed"
  "https://www.aitechtalk.com/feed"
  "https://www.technologyreview.com/topic/artificial-intelligence/feed"
  "https://venturebeat.com/category/ai/feed/"
  "https://www.theverge.com/rss/ai-artificial-intelligence/index.xml"
  "https://feeds.arstechnica.com/arstechnica/technology-lab"
  "https://www.infoq.cn/feed"
  "https://www.marktechpost.com/feed/"
  "https://syncedreview.com/feed/"
  "https://sspai.com/feed"
  "https://www.geekpark.net/rss"
)

# 实测从这台服务器不可用的源（留档，避免重复踩坑）：
#   https://ai.googleblog.com/feeds/posts/default   连接超时
#   https://huggingface.co/blog/feed.xml             连接超时
#   https://www.anthropic.com/news/rss.xml           404
#   https://allenai.org/blog/rss.xml                 403
#   https://bair.berkeley.edu/blog/feed.xml          超时
#   https://hai.stanford.edu/news/rss.xml            无法识别为 feed
#   https://www.ml.cmu.edu/news/news.rss             404
#   https://www.jiqizhixin.com/rss                   302 跳到 data-service，且非 feed
#   https://www.newsmartbasic.com/feed               DNS 解析失败
#   https://www.aitechtalk.com/feed                  DNS 解析失败
#   https://venturebeat.com/category/ai/feed/        429 限流
#   https://36kr.com/feed                            无法识别为 feed

echo "==> 当前订阅源："
curl -sS -H "X-Auth-Token: $API_KEY" "$BASE/v1/feeds" | head -c 400
echo

ok=0; fail=0
for url in "${FEEDS[@]}"; do
  code=$(curl -sS -o /tmp/feed_resp.json -w "%{http_code}" -X POST \
    -H "X-Auth-Token: $API_KEY" \
    -H "Content-Type: application/json" \
    -d "{\"feed_url\": \"$url\"}" \
    "$BASE/v1/feeds")
  if [ "$code" = "200" ] || [ "$code" = "201" ]; then
    echo "  OK   $url"
    ok=$((ok+1))
  else
    echo "  FAIL ($code) $url  $(head -c 120 /tmp/feed_resp.json)"
    fail=$((fail+1))
  fi
done

echo "==> 添加成功 $ok 个，失败 $fail 个"
echo "==> 订阅源列表："
curl -sS -H "X-Auth-Token: $API_KEY" "$BASE/v1/feeds" \
  | python3 -c "
import json,sys
data = json.load(sys.stdin)
for f in data:
    print(f\"  [{f['id']:>3}] {f['title'][:42]:<42} {f['feed_url']}\")
print('total:', len(data))
"
