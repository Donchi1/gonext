package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// APIKeyGateway powers the $9/mo Cloud API Key tier for standalone @gonext/core users.
type APIKeyGateway struct {
	rdb *redis.Client
}

func NewAPIKeyGateway(rdb *redis.Client) *APIKeyGateway {
	return &APIKeyGateway{rdb: rdb}
}

func (g *APIKeyGateway) authenticate(r *http.Request) (string, bool) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if key == "" {
		return "", false
	}
	projectID, err := g.rdb.Get(r.Context(), "gonext:apikey:"+key).Result()
	if err != nil || projectID == "" {
		return "", false
	}
	return projectID, true
}

// HandleRegisterTimer receives sleep wake-up schedules from standalone @gonext/core apps (`POST /v1/timers`).
func (g *APIKeyGateway) HandleRegisterTimer(w http.ResponseWriter, r *http.Request) {
	projectID, ok := g.authenticate(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		RunID       string `json:"runId"`
		WakeAtMs    int64  `json:"wakeAtMs"`
		CallbackURL string `json:"callbackUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RunID == "" || req.CallbackURL == "" {
		http.Error(w, "invalid timer payload", http.StatusBadRequest)
		return
	}

	jobData, _ := json.Marshal(map[string]string{
		"projectId":   projectID,
		"runId":       req.RunID,
		"callbackUrl": req.CallbackURL,
	})

	// Store in global cloud timer ZSET so the 100ms poller wakes up the user's endpoint on time
	if err := g.rdb.ZAdd(r.Context(), "gonext:cloud:timers", redis.Z{
		Score:  float64(req.WakeAtMs),
		Member: string(jobData),
	}).Err(); err != nil {
		http.Error(w, "failed to schedule timer", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// HandleTelemetry ingests live step events from @gonext/core (`POST /v1/telemetry`) for your hosted dashboard.
func (g *APIKeyGateway) HandleTelemetry(w http.ResponseWriter, r *http.Request) {
	projectID, ok := g.authenticate(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var event map[string]any
	if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
		http.Error(w, "invalid telemetry payload", http.StatusBadRequest)
		return
	}

	runID, _ := event["runId"].(string)
	if runID == "" {
		http.Error(w, "missing runId", http.StatusBadRequest)
		return
	}

	eventBytes, _ := json.Marshal(event)
	listKey := fmt.Sprintf("gonext:cloud:runs:%s:%s", projectID, runID)

	pipe := g.rdb.Pipeline()
	pipe.RPush(r.Context(), listKey, string(eventBytes))
	pipe.Expire(r.Context(), listKey, 30*24*time.Hour) // 30-day retention for paid API key users
	_, _ = pipe.Exec(r.Context())

	w.WriteHeader(http.StatusAccepted)
}

// StartCloudWebhookWaker checks `gonext:cloud:timers` every 100ms and fires HTTP wake-ups to user apps.
func (g *APIKeyGateway) StartCloudWebhookWaker(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	client := &http.Client{Timeout: 10 * time.Second}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := fmt.Sprintf("%d", time.Now().UnixMilli())
			dueItems, err := g.rdb.ZRangeByScore(ctx, "gonext:cloud:timers", &redis.ZRangeBy{
				Min: "-inf",
				Max: now,
			}).Result()

			if err != nil || len(dueItems) == 0 {
				continue
			}

			for _, item := range dueItems {
				if removed, _ := g.rdb.ZRem(ctx, "gonext:cloud:timers", item).Result(); removed == 0 {
					continue
				}

				var job struct {
					RunID       string `json:"runId"`
					CallbackURL string `json:"callbackUrl"`
				}
				if json.Unmarshal([]byte(item), &job) == nil && job.CallbackURL != "" {
					go func(url, runID string) {
						req, err := http.NewRequest(http.MethodPost, url, bytes.NewBufferString("{}"))
						if err != nil {
							return
						}
						req.Header.Set("Content-Type", "application/json")
						req.Header.Set("x-gonext-run-id", runID)
						resp, err := client.Do(req)
						if err == nil {
							_ = resp.Body.Close()
						}
					}(job.CallbackURL, job.RunID)
				}
			}
		}
	}
}
