package runtime

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
)

// WarmWorker keeps a compiled route.go or route.rs binary alive in memory,
// communicating via newline-delimited JSON (NDJSON) over persistent stdin/stdout pipes.
type WarmWorker struct {
	binPath string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	mu      sync.Mutex
}

// NewWarmWorker boots a native binary once and keeps it warm in RAM.
func NewWarmWorker(binPath string) (*WarmWorker, error) {
	w := &WarmWorker{binPath: binPath}
	if err := w.start(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *WarmWorker) start() error {
	cmd := exec.Command(w.binPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	w.cmd = cmd
	w.stdin = stdin
	w.stdout = bufio.NewReader(stdoutPipe)
	return nil
}

// Send dispatches a request to the warm binary in ~0.15ms. If the worker crashed, it auto-restarts.
func (w *WarmWorker) Send(req NativeRequest) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	reqBytes = append(reqBytes, '\n')

	if _, err := w.stdin.Write(reqBytes); err != nil {
		// Auto-respawn if worker died
		if restartErr := w.start(); restartErr != nil {
			return nil, fmt.Errorf("worker restart failed: %w", restartErr)
		}
		if _, retryErr := w.stdin.Write(reqBytes); retryErr != nil {
			return nil, retryErr
		}
	}

	line, err := w.stdout.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("worker read error: %w", err)
	}
	return line, nil
}

// Stop cleanly shuts down the warm worker during hot-reload or server exit.
func (w *WarmWorker) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
	}
}
