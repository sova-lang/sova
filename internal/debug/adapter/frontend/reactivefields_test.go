package frontend

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestSovaReactiveFieldsListsSidecarEntries(t *testing.T) {
	project := buildReactiveFixture(t)

	fake := browser.NewFake()

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader:  pr,
			Writer:  adapterOut,
			Browser: fake,
			Logger:  func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{
		"url":         "http://x",
		"projectRoot": project,
	})

	resp := client.request(t, "sovaReactiveFields", nil)
	if !resp.Success {
		t.Fatalf("sovaReactiveFields failed: %s", resp.Message)
	}

	raw, _ := json.Marshal(resp.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	fields, _ := body["fields"].([]any)
	if len(fields) == 0 {
		t.Fatalf("no reactive fields returned; body=%s", raw)
	}

	sawCount := false
	sawTitle := false
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		switch f["field"] {
		case "count":
			sawCount = true
		case "title":
			sawTitle = true
		}
	}

	if !sawCount || !sawTitle {
		t.Errorf("reactive-field list missing expected entries; got %+v", fields)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestSovaReactiveFieldsEmptyWithoutMapper(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{"url": "http://x"})

	resp := client.request(t, "sovaReactiveFields", nil)
	if !resp.Success {
		t.Fatalf("sovaReactiveFields should succeed even without mapper: %s", resp.Message)
	}

	raw, _ := json.Marshal(resp.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	fields, _ := body["fields"].([]any)
	if len(fields) != 0 {
		t.Errorf("want empty fields without mapper; got %+v", fields)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func buildReactiveFixture(t *testing.T) string {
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

	main := `package repro on frontend

type Counter {
    @reactive count: int = 0
    @reactive title: string = "hi"
}

func main() {
    let c = new Counter()
    c.count = 1
    c.title = "hello"
    println(c.title)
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

	if _, err := os.Stat(filepath.Join(root, ".output", "output.js.sova-debug.json")); err != nil {
		t.Fatalf("no sidecar produced: %v", err)
	}

	return root
}

var _ = strings.Contains // avoid unused-import churn if the helpers move
