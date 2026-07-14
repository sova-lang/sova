//go:build livesmoke

package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"sova/internal/debug/dap"
	"sova/internal/debug/delve"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
)

// TestLiveDelveEndToEnd runs the whole Sova backend adapter
// against a real dlv dap subprocess against a real compiled
// Sova program: sets a Sova breakpoint, launches, waits for
// the stopped event, walks the stack, asserts the frame points
// at .sova, disconnects. Requires dlv on PATH; gated behind
// //go:build livesmoke so a CI without dlv installed doesn't
// pull the binary just to smoke.
//
// Run manually:
//
//   PATH="$HOME/go/bin:$PATH" go test \
//     -tags=livesmoke -run TestLiveDelveEndToEnd \
//     ./internal/debug/adapter/backend/... -v
func TestLiveDelveEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("dlv"); err != nil {
		t.Skipf("dlv not on PATH: %v", err)
	}

	project := buildBackendFixture(t)

	binaryPath := filepath.Join(project, "dist", "output")
	if _, err := os.Stat(binaryPath); err != nil {
		t.Fatalf("no binary at %s: %v", binaryPath, err)
	}

	doc, err := sidecar.ParseFile(filepath.Join(project, ".output", "output.go.sova-debug.json"))
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}

	m, err := mapping.NewGo(filepath.Join(project, ".output", "output.go"), doc)
	if err != nil {
		t.Fatalf("mapping.NewGo: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	client, err := delve.Spawn(ctx, delve.Options{Log: os.Stderr, LaunchWait: 15 * time.Second})
	if err != nil {
		t.Fatalf("delve.Spawn: %v", err)
	}

	defer client.Close()

	ideR, ideW := io.Pipe()

	adapterOut := &liveBuffer{}

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: ideR,
			Writer: adapterOut,
			Delve:  client,
			Mapper: m,
			Logger: func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	send := func(seq int, cmd string, args any) {
		body, err := json.Marshal(map[string]any{
			"seq":       seq,
			"type":      "request",
			"command":   cmd,
			"arguments": args,
		})
		if err != nil {
			t.Fatalf("marshal %s: %v", cmd, err)
		}

		if err := dap.WriteMessage(ideW, body); err != nil {
			t.Fatalf("write %s: %v", cmd, err)
		}
	}

	waitForCommand := func(cmd string, timeout time.Duration) map[string]any {
		deadline := time.Now().Add(timeout)
		baseline := 0
		for time.Now().Before(deadline) {
			data := adapterOut.Bytes()
			if len(data) > baseline {
				r := bufio.NewReader(bytes.NewReader(data))
				consumed := 0
				for {
					payload, err := dap.ReadMessage(r)
					if err != nil {
						break
					}

					consumed = len(data) - r.Buffered()

					var m map[string]any
					if err := json.Unmarshal(payload, &m); err != nil {
						continue
					}

					if m["type"] == "response" && m["command"] == cmd {
						adapterOut.consume(consumed)
						return m
					}

					if cmd == "stopped" && m["type"] == "event" && m["event"] == "stopped" {
						adapterOut.consume(consumed)
						return m
					}
				}

				baseline = len(data)
			}

			time.Sleep(20 * time.Millisecond)
		}

		t.Fatalf("timeout waiting for %s", cmd)
		return nil
	}

	send(1, "initialize", map[string]any{"adapterID": "sova-backend"})
	waitForCommand("initialize", 10*time.Second)

	send(2, "launch", map[string]any{
		"mode":        "exec",
		"program":     binaryPath,
		"stopOnEntry": false,
		"cwd":         filepath.Join(project, ".output"),
	})

	launchResp := waitForCommand("launch", 20*time.Second)
	if launchResp["success"] != true {
		t.Fatalf("launch failed: %v", launchResp["message"])
	}

	send(3, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": "src/main.sova"},
		"breakpoints": []any{map[string]any{"line": 4}},
	})

	bpResp := waitForCommand("setBreakpoints", 10*time.Second)
	if bpResp["success"] != true {
		t.Fatalf("setBreakpoints failed: %v", bpResp["message"])
	}

	bps := bpResp["body"].(map[string]any)["breakpoints"].([]any)
	if len(bps) < 1 {
		t.Fatalf("no breakpoints in response: %+v", bpResp)
	}

	first := bps[0].(map[string]any)
	if !first["verified"].(bool) {
		t.Fatalf("bp not verified: %+v", first)
	}

	if line, ok := first["line"].(float64); !ok || int(line) != 4 {
		t.Errorf("bp line in response = %v; want 4 (original Sova line)", first["line"])
	}

	send(4, "configurationDone", map[string]any{})
	waitForCommand("configurationDone", 10*time.Second)

	stoppedEvent := waitForCommand("stopped", 20*time.Second)
	if body, ok := stoppedEvent["body"].(map[string]any); ok {
		t.Logf("stopped: %+v", body)
	}

	send(5, "stackTrace", map[string]any{"threadId": 1})
	stackResp := waitForCommand("stackTrace", 10*time.Second)

	frames := stackResp["body"].(map[string]any)["stackFrames"].([]any)
	if len(frames) == 0 {
		t.Fatalf("no stack frames")
	}

	top := frames[0].(map[string]any)
	if src, ok := top["source"].(map[string]any); ok {
		if path, ok := src["path"].(string); !ok || !strings.HasSuffix(path, "main.sova") {
			t.Errorf("top frame source.path = %v; want .../main.sova", src["path"])
		}
	}

	if line, ok := top["line"].(float64); !ok || int(line) < 3 || int(line) > 5 {
		t.Errorf("top frame line = %v; want ~4 (near the breakpoint)", top["line"])
	}

	send(6, "disconnect", map[string]any{"terminateDebuggee": true})
	waitForCommand("disconnect", 10*time.Second)

	_ = ideW.Close()

	select {
	case err := <-done:
		if err != nil && err != io.EOF && err != context.Canceled {
			t.Logf("adapter loop returned: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("adapter did not shut down after disconnect")
	}
}

type liveBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *liveBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *liveBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()

	out := make([]byte, b.buf.Len())
	copy(out, b.buf.Bytes())
	return out
}

func (b *liveBuffer) consume(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if n <= 0 {
		return
	}

	if n > b.buf.Len() {
		n = b.buf.Len()
	}

	b.buf.Next(n)
}

var _ = runtime.GOOS
