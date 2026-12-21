package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrWorkflowSleeping signals the runtime that this workflow is suspended at $0 cost
// until its wake-up timestamp in Redis expires.
var ErrWorkflowSleeping = errors.New("workflow_sleeping")

// WorkflowContext holds the Redis connection and unique execution ID for a workflow run.
type WorkflowContext struct {
	ctx   context.Context
	rdb   *redis.Client
	RunID string
}

// NewWorkflowContext creates a new durable execution context for a single workflow run.
func NewWorkflowContext(ctx context.Context, rdb *redis.Client, runID string) *WorkflowContext {
	return &WorkflowContext{
		ctx:   ctx,
		rdb:   rdb,
		RunID: runID,
	}
}

// Run executes a named step with automatic Redis checkpointing and exponential backoff retries.
// If the step already completed before a restart/sleep, it returns the cached output immediately.
func Run[T any](w *WorkflowContext, stepID string, retries int, fn func() (T, error)) (T, error) {
	var zero T
	stateKey := fmt.Sprintf("gonext:run:%s", w.RunID)

	// 1. Check Redis cache first: if this step already ran, skip execution and return saved result.
	if cached, err := w.rdb.HGet(w.ctx, stateKey, "step:"+stepID).Result(); err == nil {
		var record struct {
			Output T `json:"output"`
		}
		if json.Unmarshal([]byte(cached), &record) == nil {
			return record.Output, nil
		}
	}

	// 2. Execute the step function with exponential backoff retries on failure.
	var result T
	var execErr error
	for attempt := 0; attempt <= retries; attempt++ {
		result, execErr = fn()
		if execErr == nil {
			break
		}
		if attempt < retries {
			backoff := time.Duration(1<<attempt) * 200 * time.Millisecond
			time.Sleep(backoff)
		}
	}

	// If all retries failed, record the failure in Redis for the dashboard and return the error.
	if execErr != nil {
		errRecord, _ := json.Marshal(map[string]any{
			"stepId":    stepID,
			"status":    "FAILED",
			"error":     execErr.Error(),
			"updatedAt": time.Now().UTC().Format(time.RFC3339),
		})
		_ = w.rdb.HSet(w.ctx, stateKey, "step:"+stepID, errRecord).Err()
		return zero, fmt.Errorf("step %q failed after %d retries: %w", stepID, retries, execErr)
	}

	// 3. Save the successful step output to Redis so it survives crashes and sleep cycles.
	payload, err := json.Marshal(map[string]any{
		"stepId":    stepID,
		"status":    "COMPLETED",
		"output":    result,
		"updatedAt": time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return zero, err
	}

	if err := w.rdb.HSet(w.ctx, stateKey, "step:"+stepID, payload).Err(); err != nil {
		return zero, err
	}
	w.rdb.Expire(w.ctx, stateKey, 7*24*time.Hour) // Retain workflow history for 7 days

	return result, nil
}

// Sleep schedules a wake-up timestamp in a Redis Sorted Set (ZSET) and suspends the worker.
func (w *WorkflowContext) Sleep(stepID string, d time.Duration) error {
	stateKey := fmt.Sprintf("gonext:run:%s", w.RunID)
	sleepField := "sleep:" + stepID

	// 1. Check if this sleep step was already scheduled or completed.
	if status, err := w.rdb.HGet(w.ctx, stateKey, sleepField).Result(); err == nil {
		if status == "DONE" {
			return nil
		}
		var wakeAtMs int64
		if _, scanErr := fmt.Sscanf(status, "%d", &wakeAtMs); scanErr == nil {
			if time.Now().UnixMilli() >= wakeAtMs {
				_ = w.rdb.HSet(w.ctx, stateKey, sleepField, "DONE").Err()
				return nil
			}
		}
		return ErrWorkflowSleeping
	}

	// 2. Schedule the wake-up timestamp in Redis Sorted Set `gonext:timers`.
	wakeAt := time.Now().Add(d).UnixMilli()
	pipe := w.rdb.Pipeline()
	pipe.HSet(w.ctx, stateKey, sleepField, fmt.Sprintf("%d", wakeAt))
	pipe.HSet(w.ctx, stateKey, "_status", "SLEEPING")
	pipe.ZAdd(w.ctx, "gonext:timers", redis.Z{
		Score:  float64(wakeAt),
		Member: w.RunID,
	})
	if _, err := pipe.Exec(w.ctx); err != nil {
		return err
	}

	return ErrWorkflowSleeping
}
