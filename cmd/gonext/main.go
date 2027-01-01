package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gonext/packages/cli"
	"gonext/packages/runtime"

	"github.com/redis/go-redis/v9"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "gonext",
		Short: "Zero-timeout polyglot runtime & durable workflows for Next.js",
	}

	// 1. `gonext login <api-key>` -> Saves API key locally for billing & deployment
	loginCmd := &cobra.Command{
		Use:   "login [api-key]",
		Short: "Authenticate CLI with your goNext Cloud API Key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, _ := os.UserHomeDir()
			credDir := filepath.Join(home, ".gonext")
			_ = os.MkdirAll(credDir, 0755)
			data, _ := json.MarshalIndent(map[string]string{"apiKey": strings.TrimSpace(args[0])}, "", "  ")
			if err := os.WriteFile(filepath.Join(credDir, "credentials.json"), data, 0600); err != nil {
				return err
			}
			fmt.Println("✅ Saved API key to ~/.gonext/credentials.json")
			return nil
		},
	}

	// 2. `gonext init` -> Creates AI editor rules
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Generate .cursorrules and CLAUDE.md for AI coding editors",
		RunE: func(cmd *cobra.Command, args []string) error {
			rules := `# goNext AI & Vibe-Coder Rules
- Use standard Next.js App Router for React UI pages.
- Add "use gonext"; at line 1 of any route.js/ts needing zero timeouts or high concurrency.
- Import { serveWorkflow } from "@gonext/core" and use step.run() + step.sleep() for durable jobs.
- Write plain English in app/infra.prompt to declare WebSocket rooms, Redis KV stores, or crons.
`
			_ = os.WriteFile(".cursorrules", []byte(rules), 0644)
			_ = os.WriteFile("CLAUDE.md", []byte(rules), 0644)
			fmt.Println("✅ Generated .cursorrules and CLAUDE.md!")
			return nil
		},
	}

	// 3. `gonext deploy` -> Compiles all routes, writes Next.js rewrites, and deploys to Control Plane
	deployCmd := &cobra.Command{
		Use:   "deploy",
		Short: "Build and deploy goNext routes to your cloud runtime",
		RunE: func(cmd *cobra.Command, args []string) error {
			apiKey := resolveAPIKey()
			if apiKey == "" {
				return fmt.Errorf("missing API key: run `gonext login <your-api-key>` or set GONEXT_API_KEY")
			}

			cwd, err := os.Getwd()
			if err != nil {
				return err
			}

			manifest, err := cli.ScanAppDirectory(cwd)
			if err != nil {
				return err
			}

			// Compile JS bundles and cross-compile Go/Rust for Linux cloud runners
			for _, r := range manifest.Routes {
				switch r.Runtime {
				case cli.RuntimeJS:
					if _, err := cli.BundleJSRoute(cwd, r); err != nil {
						return err
					}
				case cli.RuntimeGo:
					outBin := filepath.Join(cwd, ".gonext", "bin", strings.ReplaceAll(strings.TrimPrefix(r.URLPath, "/"), "/", "_")+"_go")
					_ = os.MkdirAll(filepath.Dir(outBin), 0755)
					c := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, filepath.Join(cwd, r.SourceFile))
					c.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
					if out, err := c.CombinedOutput(); err != nil {
						return fmt.Errorf("failed building %s: %s", r.SourceFile, string(out))
					}
				case cli.RuntimeRust:
					if _, err := runtime.CompileRustRoute(cwd, r.SourceFile, r.URLPath); err != nil {
						fmt.Printf("⚠️ Skipping %s: %v\n", r.SourceFile, err)
					}
				}
			}

			// Save manifest & Next.js rewrites
			manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
			_ = os.WriteFile(filepath.Join(cwd, ".gonext", "gonext.manifest.json"), manifestBytes, 0644)

			cloudURL := os.Getenv("GONEXT_CLOUD_URL")
			if cloudURL == "" {
				cloudURL = "http://localhost:8080" // Defaults to local Control Plane for testing; set to https://gonext.run in prod
			}
			_ = cli.WriteNextRewrites(cwd, manifest, cloudURL)
			_ = cli.GenerateSDKs(cwd, manifest, cloudURL)

			// Archive .gonext/ into tar.gz in memory and upload to Control Plane
			tarBuf, err := archiveFolder(filepath.Join(cwd, ".gonext"))
			if err != nil {
				return err
			}

			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, _ := writer.CreateFormFile("bundle", "gonext-bundle.tar.gz")
			_, _ = io.Copy(part, tarBuf)
			_ = writer.Close()

			req, _ := http.NewRequest(http.MethodPost, cloudURL+"/v1/deploy", &body)
			req.Header.Set("Authorization", "Bearer "+apiKey)
			req.Header.Set("Content-Type", writer.FormDataContentType())

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("deploy request failed: %w", err)
			}
			defer resp.Body.Close()

			respBody, _ := io.ReadAll(resp.Body)
			if resp.StatusCode >= 300 {
				return fmt.Errorf("deploy rejected (%d): %s", resp.StatusCode, string(respBody))
			}

			fmt.Printf("🚀 Deployed %d routes successfully!\n%s\n", len(manifest.Routes), string(respBody))
			return nil
		},
	}

	// 4. `gonext dev` -> Local development runtime & inspector
	devCmd := &cobra.Command{
		Use:   "dev",
		Short: "Start the unified goNext local runtime and visual inspector",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			manifest, err := cli.ScanAppDirectory(cwd)
			if err != nil {
				return err
			}
			_ = cli.GenerateSDKs(cwd, manifest, "http://localhost:3000")

			redisAddr := os.Getenv("REDIS_ADDR")
			if redisAddr == "" {
				redisAddr = "localhost:6379"
			}
			rdb := redis.NewClient(&redis.Options{Addr: redisAddr})
			return cli.StartDevProxy(cwd, manifest, rdb)
		},
	}

	rootCmd.AddCommand(loginCmd, initCmd, deployCmd, devCmd)
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func resolveAPIKey() string {
	if k := os.Getenv("GONEXT_API_KEY"); k != "" {
		return k
	}
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, ".gonext", "credentials.json"))
	if err != nil {
		return ""
	}
	var creds struct {
		APIKey string `json:"apiKey"`
	}
	_ = json.Unmarshal(b, &creds)
	return creds.APIKey
}

func archiveFolder(srcDir string) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Dir(srcDir), path)
		info, _ := d.Info()
		hdr, _ := tar.FileInfoHeader(info, "")
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})

	_ = tw.Close()
	_ = gzw.Close()
	return &buf, err
}
