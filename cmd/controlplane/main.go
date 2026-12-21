package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"compress/gzip"
	"path/filepath"
	"io"


	"gonext/packages/cli"

	"github.com/redis/go-redis/v9"
)

// Note: Ensure the import above is `redis/go-redis/v9` prefixed with `https://github.com`

func main() {
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://localhost:6379"
	}
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		panic(err)
	}
	rdb := redis.NewClient(opt)

	gateway := cli.NewAPIKeyGateway(rdb)

	// Start the 100ms Cloud Webhook Waker (powers the $9/mo API Key tier)
	go gateway.StartCloudWebhookWaker(context.Background())

	mux := http.NewServeMux()

	// 1. Register sleep wake-up timers from @gonext/core (`GONEXT_API_KEY`)
	mux.HandleFunc("/v1/timers", gateway.HandleRegisterTimer)

	// 2. Ingest real-time step events for the hosted dashboard
	mux.HandleFunc("/v1/telemetry", gateway.HandleTelemetry)

	// 3. Dashboard endpoint: Fetch step history for a run (`GET /v1/runs?runId=...`)
	mux.HandleFunc("/v1/runs", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		projectID, err := rdb.Get(r.Context(), "gonext:apikey:"+key).Result()
		if err != nil || projectID == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		runID := r.URL.Query().Get("runId")
		events, _ := rdb.LRange(r.Context(), fmt.Sprintf("gonext:cloud:runs:%s:%s", projectID, runID), 0, -1).Result()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[" + strings.Join(events, ",") + "]"))
	})

	// 4. Quick helper to mint a test API key locally (`POST /v1/keys/dev`)
	mux.HandleFunc("/v1/keys/dev", func(w http.ResponseWriter, r *http.Request) {
		testKey := "gn_live_demo_key_123"
		_ = rdb.Set(r.Context(), "gonext:apikey:"+testKey, "proj_demo", 0).Err()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"apiKey": testKey, "projectId": "proj_demo"})
	})

		// 5. Receive `gonext deploy` uploads (`POST /v1/deploy`), enforce billing tier, and activate routes
	mux.HandleFunc("/v1/deploy", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		projectID, err := rdb.Get(r.Context(), "gonext:apikey:"+key).Result()
		if err != nil || projectID == "" {
			http.Error(w, "unauthorized: invalid API key", http.StatusUnauthorized)
			return
		}

		// Check billing/plan status in Redis (set by your Stripe/Lemon Squeezy webhook)
		plan, _ := rdb.Get(r.Context(), "gonext:plan:"+projectID).Result()
		if plan == "suspended" {
			http.Error(w, "payment required: please upgrade your plan at gonext.run", http.StatusPaymentRequired)
			return
		}

		if err := r.ParseMultipartForm(50 << 20); err != nil {
			http.Error(w, "invalid bundle upload", http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("bundle")
		if err != nil {
			http.Error(w, "missing bundle file", http.StatusBadRequest)
			return
		}
		defer file.Close()

		// Save deployment artifacts to local disk (or S3/R2 in production)
		deployDir := filepath.Join("deployments", projectID)
		_ = os.RemoveAll(deployDir)
		_ = os.MkdirAll(deployDir, 0755)

		gzr, err := gzip.NewReader(file)
		if err != nil {
			http.Error(w, "invalid gzip archive", http.StatusBadRequest)
			return
		}
		defer gzr.Close()

		tr := tar.NewReader(gzr)
		var routeCount int
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil || hdr.Typeflag != tar.TypeReg {
				continue
			}
			targetPath := filepath.Join(deployDir, filepath.Clean(hdr.Name))
			_ = os.MkdirAll(filepath.Dir(targetPath), 0755)
			outFile, _ := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY, os.FileMode(hdr.Mode))
			_, _ = io.Copy(outFile, tr)
			_ = outFile.Close()

			if strings.HasSuffix(hdr.Name, "gonext.manifest.json") {
				b, _ := os.ReadFile(targetPath)
				_ = rdb.Set(r.Context(), "gonext:active_manifest:"+projectID, b, 0).Err()
				var m cli.Manifest
				if json.Unmarshal(b, &m) == nil {
					routeCount = len(m.Routes)
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":    "live",
			"projectId": projectID,
			"routes":    routeCount,
			"endpoint":  fmt.Sprintf("http://localhost:8080/p/%s", projectID),
		})
	})


	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	fmt.Printf("☁️  goNext Control Plane & API Key Gateway listening on :%s\n", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		panic(err)
	}
}
