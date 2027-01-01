package cli

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"gonext/packages/durable"
	"gonext/packages/runtime"

	"github.com/redis/go-redis/v9"
)

//go:embed inspector.html
var inspectorHTML []byte

type RequestLog struct {
	Timestamp string  `json:"timestamp"`
	Method    string  `json:"method"`
	Path      string  `json:"path"`
	Runtime   string  `json:"runtime"`
	LatencyMs float64 `json:"latencyMs"`
}

func StartDevProxy(projectRoot string, manifest *Manifest, rdb *redis.Client) error {
	var stateMu sync.RWMutex
	jsBundles := make(map[string]string)
	warmWorkers := make(map[string]*runtime.WarmWorker)
	routes := make(map[string]RouteEntry)

	// Compile & warm up all detected JS, Go, and Rust endpoints
	buildAll := func(m *Manifest) error {
		stateMu.Lock()
		defer stateMu.Unlock()

		for _, w := range warmWorkers {
			w.Stop()
		}
		warmWorkers = make(map[string]*runtime.WarmWorker)
		jsBundles = make(map[string]string)
		routes = make(map[string]RouteEntry)

		for _, r := range m.Routes {
			routes[r.URLPath] = r
			switch r.Runtime {
			case RuntimeJS:
				b, err := BundleJSRoute(projectRoot, r)
				if err != nil {
					return err
				}
				jsBundles[r.URLPath] = b
			case RuntimeGo:
				bin, err := runtime.CompileGoRoute(projectRoot, r.SourceFile, r.URLPath)
				if err != nil {
					return err
				}
				w, err := runtime.NewWarmWorker(bin)
				if err != nil {
					return err
				}
				warmWorkers[r.URLPath] = w
			case RuntimeRust:
				bin, err := runtime.CompileRustRoute(projectRoot, r.SourceFile, r.URLPath)
				if err != nil {
					fmt.Printf("⚠️ Skipping %s locally: %v\n", r.SourceFile, err)
					continue
				}
				w, err := runtime.NewWarmWorker(bin)
				if err != nil {
					return err
				}
				warmWorkers[r.URLPath] = w
			}
		}
		manifest = m
		return nil
	}

	if err := buildAll(manifest); err != nil {
		return err
	}

	// Start Always-On Durable Timer Poller (replaces Inngest scheduler)
	go durable.StartTimerPoller(context.Background(), rdb, func(runID string) {
		fmt.Printf("⏰ Waking durable workflow run: %s\n", runID)
	})

	// Start Native 10k WebSocket Room Hub (replaces Pusher/Ably)
	roomHub := runtime.NewRoomHub(rdb)

	var logs []RequestLog
	var logMu sync.Mutex
	addLog := func(method, path, rt string, start time.Time) {
		logMu.Lock()
		defer logMu.Unlock()
		logs = append([]RequestLog{{
			Timestamp: time.Now().Format("15:04:05"),
			Method:    method,
			Path:      path,
			Runtime:   rt,
			LatencyMs: float64(time.Since(start).Microseconds()) / 1000.0,
		}}, logs...)
		if len(logs) > 50 {
			logs = logs[:50]
		}
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/_gonext", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(inspectorHTML)
	})

	mux.HandleFunc("/_gonext/api/stats", func(w http.ResponseWriter, r *http.Request) {
		logMu.Lock()
		stateMu.RLock()
		defer stateMu.RUnlock()
		defer logMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"routes": manifest.Routes, "logs": logs})
	})

	// Hot-Reload Trigger Endpoint (called on save or from Inspector UI)
	mux.HandleFunc("/_gonext/api/reload", func(w http.ResponseWriter, r *http.Request) {
		m, err := ScanAppDirectory(projectRoot)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if err := buildAll(m); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	// Native WebSocket Rooms (/ws/*)
	mux.HandleFunc("/ws/", func(w http.ResponseWriter, r *http.Request) {
		roomID := strings.TrimPrefix(r.URL.Path, "/ws/")
		roomHub.ServeWS(w, r, roomID)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		stateMu.RLock()
		rt, ok := routes[r.URL.Path]
		worker := warmWorkers[r.URL.Path]
		bundle := jsBundles[r.URL.Path]
		stateMu.RUnlock()

		if ok {
			body, _ := io.ReadAll(r.Body)

			if rt.Runtime == RuntimeJS {
				var payload map[string]any
				if len(body) > 0 {
					_ = json.Unmarshal(body, &payload)
				}
				wCtx := durable.NewWorkflowContext(r.Context(), rdb, fmt.Sprintf("run_%d", time.Now().UnixNano()))
				res, err := runtime.ExecuteJSBundle(bundle, payload, wCtx)
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(res)
				addLog(r.Method, r.URL.Path, "goNext (JS)", start)
				return
			}

			if (rt.Runtime == RuntimeGo || rt.Runtime == RuntimeRust) && worker != nil {
				if len(body) == 0 {
					body = []byte("{}")
				}
				outBytes, err := worker.Send(runtime.NativeRequest{
					Method: r.Method,
					Path:   r.URL.Path,
					Body:   body,
				})
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				label := "goNext (Warm Go)"
				if rt.Runtime == RuntimeRust {
					label = "goNext (Warm Rust)"
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(outBytes)
				addLog(r.Method, r.URL.Path, label, start)
				return
			}
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body style="font-family:monospace;padding:32px;background:#09090b;color:#fff"><h1>⚡ goNext Warm Polyglot Engine</h1><p><a href="/_gonext" style="color:#10b981">Open Visual Inspector →</a></p></body></html>`))
		addLog(r.Method, r.URL.Path, "Next.js (UI)", start)
	})

	fmt.Println("🚀 goNext Warm Engine running at http://localhost:3000  |  Inspector: http://localhost:3000/_gonext")
	return http.ListenAndServe(":3000", mux)
}
