package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// NativeRequest is the clean JSON envelope passed into route.go and route.rs binaries.
type NativeRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// CompileGoRoute compiles a route.go or workflow.go file into a native executable binary.
func CompileGoRoute(projectRoot, sourceRelPath, urlPath string) (string, error) {
	safeName := sanitizeRouteName(urlPath) + "_go"
	outBin := filepath.Join(projectRoot, ".gonext", "bin", safeName)
	if err := os.MkdirAll(filepath.Dir(outBin), 0755); err != nil {
		return "", err
	}

	srcFile := filepath.Join(projectRoot, sourceRelPath)
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, srcFile)
	cmd.Dir = projectRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build failed for %s: %s (%w)", sourceRelPath, string(out), err)
	}

	return outBin, nil
}

// CompileRustRoute compiles a route.rs or workflow.rs file into an optimized native binary.
func CompileRustRoute(projectRoot, sourceRelPath, urlPath string) (string, error) {
	safeName := sanitizeRouteName(urlPath) + "_rs"
	outBin := filepath.Join(projectRoot, ".gonext", "bin", safeName)
	if err := os.MkdirAll(filepath.Dir(outBin), 0755); err != nil {
		return "", err
	}

	srcFile := filepath.Join(projectRoot, sourceRelPath)
	cmd := exec.Command("rustc", "-O", srcFile, "-o", outBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("rustc build failed for %s: %s (%w)", sourceRelPath, string(out), err)
	}

	return outBin, nil
}

// ExecuteNativeBinary runs a compiled Go or Rust route binary, passing the HTTP request via stdin.
func ExecuteNativeBinary(ctx context.Context, binPath string, req NativeRequest) ([]byte, error) {
	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, binPath)
	cmd.Stdin = bytes.NewReader(reqBytes)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("native worker error: %s (%w)", stderr.String(), err)
	}

	return stdout.Bytes(), nil
}

func sanitizeRouteName(urlPath string) string {
	s := strings.TrimPrefix(urlPath, "/")
	if s == "" {
		return "root"
	}
	return strings.NewReplacer("/", "_", ":", "param_", "*", "all_").Replace(s)
}
