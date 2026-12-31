package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// RuntimeType classifies how goNext compiles and executes each route.
type RuntimeType string

const (
	RuntimeJS     RuntimeType = "js-isolate"  // "use gonext" JS/TS route
	RuntimeGo     RuntimeType = "go-native"   // route.go / workflow.go
	RuntimeRust   RuntimeType = "rust-native" // route.rs / workflow.rs
	RuntimePrompt RuntimeType = "prompt-hcl"  // *.prompt infrastructure file
)

// RouteEntry represents a single goNext-managed endpoint or workflow.
type RouteEntry struct {
	URLPath    string      `json:"urlPath"`
	SourceFile string      `json:"sourceFile"`
	Runtime    RuntimeType `json:"runtime"`
	Durable    bool        `json:"durable"`
}

// Manifest holds all scanned goNext routes for the dev proxy and cloud edge router.
type Manifest struct {
	AppDir string       `json:"appDir"`
	Routes []RouteEntry `json:"routes"`
}

// ScanAppDirectory walks `app/` or `src/app/` and detects all goNext routes and .prompt files.
func ScanAppDirectory(projectRoot string) (*Manifest, error) {
	appDir := filepath.Join(projectRoot, "app")
	if _, err := os.Stat(appDir); err != nil {
		appDir = filepath.Join(projectRoot, "src", "app")
	}
	if _, err := os.Stat(appDir); err != nil {
		return nil, fmt.Errorf("could not find app/ or src/app/ directory in %s", projectRoot)
	}

	manifest := &Manifest{
		AppDir: appDir,
		Routes: []RouteEntry{},
	}

	err := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}

		name := d.Name()
		rel, _ := filepath.Rel(projectRoot, path)
		rel = filepath.ToSlash(rel)

		switch {
		case name == "route.go" || name == "workflow.go":
			manifest.Routes = append(manifest.Routes, RouteEntry{
				URLPath:    filePathToURL(appDir, path),
				SourceFile: rel,
				Runtime:    RuntimeGo,
				Durable:    name == "workflow.go",
			})

		case name == "route.rs" || name == "workflow.rs":
			manifest.Routes = append(manifest.Routes, RouteEntry{
				URLPath:    filePathToURL(appDir, path),
				SourceFile: rel,
				Runtime:    RuntimeRust,
				Durable:    name == "workflow.rs",
			})

		case strings.HasSuffix(name, ".prompt"):
			manifest.Routes = append(manifest.Routes, RouteEntry{
				URLPath:    filePathToURL(appDir, path),
				SourceFile: rel,
				Runtime:    RuntimePrompt,
				Durable:    false,
			})
			_ = CompilePromptFile(projectRoot, path)

		case name == "route.js" || name == "route.ts" || name == "route.mjs":
			if isGN, durable := detectGoNextRoute(path); isGN {
				manifest.Routes = append(manifest.Routes, RouteEntry{
					URLPath:    filePathToURL(appDir, path),
					SourceFile: rel,
					Runtime:    RuntimeJS,
					Durable:    durable,
				})
			}
		}
		return nil
	})

	return manifest, err
}

// detectGoNextRoute checks for `"use gonext"` at line 1 and auto-detects durability
// if the file imports `step` or `serveWorkflow` from `@gonext/core`.
func detectGoNextRoute(filePath string) (bool, bool) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return false, false
	}
	content := string(raw)
	isGN := false

	for i, line := range strings.Split(content, "\n") {
		if i > 15 {
			break
		}
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") {
			continue
		}
		clean := strings.Trim(strings.TrimSuffix(t, ";"), `"'`+"`")
		if clean == "use gonext" {
			isGN = true
		}
		break
	}

	usesSteps := strings.Contains(content, "@gonext/core") &&
		(strings.Contains(content, "step.") || strings.Contains(content, "serveWorkflow"))

	return isGN, isGN && usesSteps
}

// filePathToURL converts a Next.js App Router file path into a clean REST/WebSocket URL.
func filePathToURL(appDir, fullPath string) string {
	rel, _ := filepath.Rel(appDir, filepath.Dir(fullPath))
	if rel == "." {
		return "/"
	}
	var segs []string
	for _, s := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
			continue // Strip Next.js route groups like (auth)
		}
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			s = ":" + strings.Trim(s, "[]") // Convert [id] -> :id
		}
		segs = append(segs, s)
	}
	return "/" + strings.Join(segs, "/")
}

// BundleJSRoute uses Go's embedded esbuild to compile a "use gonext" JS/TS file into a single bundle.
func BundleJSRoute(projectRoot string, route RouteEntry) (string, error) {
	safe := strings.ReplaceAll(strings.TrimPrefix(route.URLPath, "/"), "/", "_")
	if safe == "" {
		safe = "root"
	}
	out := filepath.Join(projectRoot, ".gonext", "build", safe+".bundle.js")
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return "", err
	}

	res := api.Build(api.BuildOptions{
		EntryPoints: []string{filepath.Join(projectRoot, route.SourceFile)},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Platform:    api.PlatformNeutral,
		Format:      api.FormatCommonJS,
		External:    []string{"@gonext/core"},
	})
	if len(res.Errors) > 0 {
		return "", fmt.Errorf("esbuild error in %s: %s", route.SourceFile, res.Errors[0].Text)
	}
	return out, nil
}

// CompilePromptFile parses plain-English sentences in *.prompt and silently writes .gonext/infra.tf.json.
func CompilePromptFile(projectRoot, fullPath string) error {
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}

	tf := map[string]any{}
	pathRe := regexp.MustCompile(`(/[a-zA-Z0-9_:/-]+)`)

	for _, line := range strings.Split(string(raw), "\n") {
		l := strings.ToLower(strings.TrimSpace(line))
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") {
			continue
		}
		if strings.Contains(l, "room") || strings.Contains(l, "websocket") {
			p := "/ws/default"
			if m := pathRe.FindStringSubmatch(line); len(m) > 1 {
				p = m[1]
			}
			tf["gonext_realtime_room_default"] = map[string]any{
				"path":            p,
				"max_connections": 10000,
			}
		}
		if strings.Contains(l, "redis") || strings.Contains(l, "kv") || strings.Contains(l, "cache") {
			eviction := "lru"
			if strings.Contains(l, "never evict") {
				eviction = "none"
			}
			tf["upstash_redis_default"] = map[string]any{
				"eviction": eviction,
				"tls":      true,
			}
		}
	}

	out := filepath.Join(projectRoot, ".gonext", "infra.tf.json")
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(map[string]any{"resource": tf}, "", "  ")
	return os.WriteFile(out, b, 0644)
}


// WriteNextRewrites generates .gonext/rewrites.json so Next.js automatically proxies
// registered goNext routes to your cloud runtime without changing frontend fetch() calls.
func WriteNextRewrites(projectRoot string, manifest *Manifest, cloudBaseURL string) error {
	type RewriteRule struct {
		Source      string `json:"source"`
		Destination string `json:"destination"`
	}

	var rules []RewriteRule
	cleanBase := strings.TrimRight(cloudBaseURL, "/")

	for _, r := range manifest.Routes {
		if r.Runtime == RuntimePrompt {
			continue
		}
		// Convert :id back to Next.js :id rewrite syntax
		rules = append(rules, RewriteRule{
			Source:      r.URLPath,
			Destination: cleanBase + r.URLPath,
		})
	}

	out := filepath.Join(projectRoot, ".gonext", "rewrites.json")
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(out, b, 0644)
}
