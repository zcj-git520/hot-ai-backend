package scheduler

import (
	"context"
	"fmt"
	"log"
	"time"

	"hot-ai-backend/apps/course-import-svc/internal/source"
	"hot-ai-backend/apps/course-import-svc/internal/syncer"
)

// Start 启动 cron 循环（每分钟检查一次 schedule）
func Start(ctx context.Context, reg *source.Registry, s *syncer.Syncer) {
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			runDueSources(ctx, reg, s)
		}
	}
}

func runDueSources(ctx context.Context, reg *source.Registry, s *syncer.Syncer) {
	now := time.Now()
	for _, cfg := range reg.All() {
		if !cfg.Source.Enabled {
			continue
		}
		if cfg.Sync.Schedule == "" {
			continue
		}
		if !matchSchedule(cfg.Sync.Schedule, now) {
			continue
		}
		log.Printf("[scheduler] trigger sync for source=%s", cfg.Source.ID)
		go func(sourceID string) {
			res, err := s.Sync(ctx, sourceID, syncer.TriggerScheduled, "system")
			if err != nil {
				fmt.Printf("[scheduler] sync %s failed: %v\n", sourceID, err)
				return
			}
			fmt.Printf("[scheduler] sync %s done: created=%d updated=%d deleted=%d\n",
				sourceID, res.Stats.Created, res.Stats.Updated, res.Stats.Deleted)
		}(cfg.Source.ID)
	}
}

// matchSchedule 极简 cron 匹配：只支持 "M H * * DOW" 5 字段，粒度=分钟
// 不替换 robfig/cron，仅用于 v1 默认 disable 状态下的可读性
func matchSchedule(expr string, now time.Time) bool {
	// v1 不真解析，留接口给后续 — 返回 false 即"未到时间"
	return false
}
