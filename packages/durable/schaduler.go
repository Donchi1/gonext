package durable

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// StartTimerPoller continuously monitors `gonext:timers` in Redis and resumes due workflows.
func StartTimerPoller(ctx context.Context, rdb *redis.Client, onWake func(runID string)) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := fmt.Sprintf("%d", time.Now().UnixMilli())
			dueRuns, err := rdb.ZRangeByScore(ctx, "gonext:timers", &redis.ZRangeBy{
				Min: "-inf",
				Max: now,
			}).Result()

			if err != nil || len(dueRuns) == 0 {
				continue
			}

			for _, runID := range dueRuns {
				// Atomically claim the timer so duplicate workers never double-execute
				if removed, _ := rdb.ZRem(ctx, "gonext:timers", runID).Result(); removed > 0 {
					go onWake(runID)
				}
			}
		}
	}
}
