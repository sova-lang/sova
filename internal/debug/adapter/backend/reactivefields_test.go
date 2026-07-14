package backend

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"sova/internal/debug/dap"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
)

func TestBackendAnswersSovaReactiveFieldsLocally(t *testing.T) {
	project := buildReactiveBackendFixture(t)

	sc, err := sidecar.ParseFile(filepath.Join(project, ".output", "output.go.sova-debug.json"))
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}

	m, err := mapping.NewGo(filepath.Join(project, ".output", "output.go"), sc)
	if err != nil {
		t.Fatalf("mapping.NewGo: %v", err)
	}

	idePR, ideToAdapter := io.Pipe()
	adapterOut := &syncBuffer{}
	dlvPR, dlvSideWrite := io.Pipe()
	dlvSideBuf := &syncBuffer{}

	delve := &rwPair{r: dlvPR, w: dlvSideBuf}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: idePR, Writer: adapterOut, Delve: delve, Mapper: m,
			Logger: func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	dap.WriteMessage(ideToAdapter, payload(t, map[string]any{
		"seq": 1, "type": "request", "command": "sovaReactiveFields",
	}))

	resp := waitFrameFor(t, adapterOut, "sovaReactiveFields", 3*time.Second)

	var msg map[string]any
	_ = json.Unmarshal(resp, &msg)
	if msg["success"] != true {
		t.Fatalf("sovaReactiveFields not successful: %+v", msg)
	}

	body, _ := msg["body"].(map[string]any)
	fields, _ := body["fields"].([]any)
	if len(fields) == 0 {
		t.Fatalf("no reactive fields; body=%+v", body)
	}

	sawCounter := false
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		if f["field"] == "count" {
			sawCounter = true
			break
		}
	}

	if !sawCounter {
		t.Errorf("no 'count' in reactive-field list: %+v", fields)
	}

	select {
	case <-time.After(200 * time.Millisecond):
	}

	if dlvSideBuf.buf.Len() > 0 {
		t.Errorf("sovaReactiveFields was forwarded to dlv (should be handled locally): dlv-side received %d bytes", dlvSideBuf.buf.Len())
	}

	dap.WriteMessage(ideToAdapter, payload(t, map[string]any{
		"seq": 2, "type": "request", "command": "disconnect", "arguments": map[string]any{},
	}))
	_ = readFrameFrom(t, dlvSideBuf, 2*time.Second)
	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 500, "type": "response", "request_seq": 2, "success": true, "command": "disconnect",
	}))

	_ = ideToAdapter.Close()
	_ = dlvSideWrite.Close()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

func buildReactiveBackendFixture(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", "..", ".."))

	sovac := filepath.Join(t.TempDir(), "sovac")
	cmd := exec.Command("go", "build", "-o", sovac, ".")
	cmd.Dir = compilerRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sovac:\n%s", out)
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sova.toml"), []byte(`[package]
name = "repro"
version = "0.1.0"

[project]
entry = "src/main.sova"

[dependencies]
`), 0o644); err != nil {
		t.Fatalf("write sova.toml: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	main := `package repro on backend

type Counter {
    @reactive count: int = 0
}

func main() {
    let c = new Counter()
    c.count = 1
    println(c.count as string)
}
`

	if err := os.WriteFile(filepath.Join(root, "src", "main.sova"), []byte(main), 0o644); err != nil {
		t.Fatalf("write main.sova: %v", err)
	}

	build := exec.Command(sovac, "build", "--with-debug-info")
	build.Dir = root
	build.Env = append(os.Environ(), "SOVA_HOME="+compilerRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("sova build:\n%s", out)
	}

	return root
}
