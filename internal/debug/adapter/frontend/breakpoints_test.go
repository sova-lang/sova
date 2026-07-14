package frontend

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

func TestSetBreakpointsMapsSovaToJS(t *testing.T) {
	project := buildFixtureBundle(t)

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
			Logger:  func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")

	launch := client.request(t, "launch", map[string]any{
		"url":         "http://localhost:5173/",
		"projectRoot": project,
	})
	if !launch.Success {
		t.Fatalf("launch failed: %s", launch.Message)
	}

	sourcePath := filepath.Join(project, "src", "main.sova")

	set := client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 5}},
	})
	if !set.Success {
		t.Fatalf("setBreakpoints failed: %s", set.Message)
	}

	var body dap.SetBreakpointsResponseBody
	decodeBody(t, set.Body, &body)
	if len(body.Breakpoints) != 1 {
		t.Fatalf("want 1 breakpoint, got %d: %+v", len(body.Breakpoints), body.Breakpoints)
	}

	if !body.Breakpoints[0].Verified {
		t.Fatalf("breakpoint not verified: %+v", body.Breakpoints[0])
	}

	if len(fake.Breakpoints) != 1 {
		t.Fatalf("expected 1 CDP setBreakpointByURL call, got %d", len(fake.Breakpoints))
	}

	if !containsOutputRegex(fake.Breakpoints[0].URLRegex) {
		t.Errorf("URL regex %q does not target output.js", fake.Breakpoints[0].URLRegex)
	}

	if fake.Breakpoints[0].LineNumber < 0 {
		t.Errorf("negative generated line: %d", fake.Breakpoints[0].LineNumber)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestSetBreakpointsReplacesPriorBreakpoints(t *testing.T) {
	project := buildFixtureBundle(t)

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
			Logger:  func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{
		"url":         "http://localhost:5173/",
		"projectRoot": project,
	})

	sourcePath := filepath.Join(project, "src", "main.sova")

	client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 5}},
	})

	client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 6}},
	})

	sawRemoveBP := false
	for _, ev := range fake.Events {
		if len(ev) >= 9 && ev[:9] == "removeBP:" {
			sawRemoveBP = true
			break
		}
	}

	if !sawRemoveBP {
		t.Errorf("second setBreakpoints did not remove the prior BP; events=%v", fake.Events)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func containsOutputRegex(re string) bool {
	return len(re) > 0 && (bytes.Contains([]byte(re), []byte("output.js")) || bytes.Contains([]byte(re), []byte(`output\.js`)))
}

func buildFixtureBundle(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(compilerRoot, "go.mod")); err != nil {
		t.Fatalf("cannot find compiler root: %v", err)
	}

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

func hi(name: string): string {
    let a = 1
    let b = 2
    let c = name + " " + (a + b) as string
    return c
}

func main() {
    println(hi("world"))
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

	if _, err := os.Stat(filepath.Join(root, ".output", "output.js.map")); err != nil {
		t.Fatalf("no source map produced: %v", err)
	}

	return root
}
