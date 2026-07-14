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
	"testing"
	"time"

	"sova/internal/debug/dap"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
)

func TestTranslationRewritesSetBreakpoints(t *testing.T) {
	project := buildBackendFixture(t)

	m := loadFixtureMapper(t, project)

	sovaPath := filepath.Join(project, "src", "main.sova")

	ide, dlv, adapterOut := setupHarness(t, m)
	defer ide.close()
	defer dlv.close()

	req := payload(t, map[string]any{
		"seq":     1,
		"type":    "request",
		"command": "setBreakpoints",
		"arguments": map[string]any{
			"source":      map[string]any{"path": sovaPath},
			"breakpoints": []any{map[string]any{"line": 4}},
		},
	})

	writeFrame(t, ide.toAdapter, req)

	forwarded := readFrame(t, dlv.received)

	var msg map[string]any
	if err := json.Unmarshal(forwarded, &msg); err != nil {
		t.Fatalf("unmarshal forwarded: %v", err)
	}

	args := msg["arguments"].(map[string]any)
	source := args["source"].(map[string]any)
	if !strings.HasSuffix(source["path"].(string), "output.go") {
		t.Errorf("forwarded source.path = %v; want ...output.go", source["path"])
	}

	if source["name"] != "output.go" {
		t.Errorf("forwarded source.name = %v; want output.go", source["name"])
	}

	bps := args["breakpoints"].([]any)
	forwardedLine := intAt(bps[0].(map[string]any), "line")
	if forwardedLine <= 0 {
		t.Errorf("forwarded bp line = %d; want > 0 (real Go line)", forwardedLine)
	}

	if _, exists := args["lines"]; exists {
		t.Errorf("legacy 'lines' array should have been stripped: args=%+v", args)
	}

	resp := payload(t, map[string]any{
		"seq":         100,
		"type":        "response",
		"request_seq": 1,
		"success":     true,
		"command":     "setBreakpoints",
		"body": map[string]any{
			"breakpoints": []any{map[string]any{
				"id":       1,
				"verified": true,
				"source":   map[string]any{"path": m.GoFile()},
				"line":     forwardedLine,
			}},
		},
	})

	writeFrame(t, dlv.toAdapter, resp)

	got := readFrame(t, adapterOut)

	var respMsg map[string]any
	if err := json.Unmarshal(got, &respMsg); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	body := respMsg["body"].(map[string]any)
	bp := body["breakpoints"].([]any)[0].(map[string]any)

	if got := intAt(bp, "line"); got != 4 {
		t.Errorf("IDE response bp line = %d; want 4 (original Sova line)", got)
	}

	src := bp["source"].(map[string]any)
	if got := src["path"].(string); got != sovaPath {
		t.Errorf("IDE response bp source.path = %q; want %q", got, sovaPath)
	}
}

func TestTranslationRewritesStackTraceResponse(t *testing.T) {
	project := buildBackendFixture(t)

	m := loadFixtureMapper(t, project)

	ide, dlv, adapterOut := setupHarness(t, m)
	defer ide.close()
	defer dlv.close()

	sovaPath := filepath.Join(project, "src", "main.sova")

	req := payload(t, map[string]any{
		"seq": 1, "type": "request", "command": "setBreakpoints",
		"arguments": map[string]any{
			"source":      map[string]any{"path": sovaPath},
			"breakpoints": []any{map[string]any{"line": 4}},
		},
	})

	writeFrame(t, ide.toAdapter, req)
	fwd := readFrame(t, dlv.received)

	var fwdMsg map[string]any
	_ = json.Unmarshal(fwd, &fwdMsg)
	goLine := intAt(fwdMsg["arguments"].(map[string]any)["breakpoints"].([]any)[0].(map[string]any), "line")

	writeFrame(t, dlv.toAdapter, payload(t, map[string]any{
		"seq": 100, "type": "response", "request_seq": 1, "success": true, "command": "setBreakpoints",
		"body": map[string]any{"breakpoints": []any{map[string]any{"id": 1, "verified": true, "line": goLine}}},
	}))

	_ = readFrame(t, adapterOut)

	stack := payload(t, map[string]any{
		"seq": 101, "type": "response", "request_seq": 2, "success": true, "command": "stackTrace",
		"body": map[string]any{
			"stackFrames": []any{
				map[string]any{
					"id":     1,
					"name":   "main.fn__i_s",
					"source": map[string]any{"path": m.GoFile(), "name": "output.go"},
					"line":   goLine,
				},
			},
		},
	})

	writeFrame(t, dlv.toAdapter, stack)

	got := readFrame(t, adapterOut)

	var stackMsg map[string]any
	if err := json.Unmarshal(got, &stackMsg); err != nil {
		t.Fatalf("unmarshal stackTrace: %v", err)
	}

	frame := stackMsg["body"].(map[string]any)["stackFrames"].([]any)[0].(map[string]any)
	if got := intAt(frame, "line"); got != 4 {
		t.Errorf("stack frame line = %d; want 4", got)
	}

	frameSrc := frame["source"].(map[string]any)
	if !strings.HasSuffix(frameSrc["path"].(string), "main.sova") {
		t.Errorf("stack frame source.path = %q; want .../main.sova", frameSrc["path"])
	}
}

func TestTranslationDemanglesVariablesResponse(t *testing.T) {
	project := buildBackendFixture(t)

	m := loadFixtureMapper(t, project)

	doc, _ := sidecar.ParseFile(filepath.Join(project, ".output", "output.go.sova-debug.json"))

	var mangledMsg string
	for k, v := range doc.Syms {
		if v.Original == "msg" && v.Kind == "local" {
			mangledMsg = k
			break
		}
	}

	if mangledMsg == "" {
		t.Skip("no 'msg' local in sidecar to demangle against")
	}

	ide, dlv, adapterOut := setupHarness(t, m)
	defer ide.close()
	defer dlv.close()

	varsResp := payload(t, map[string]any{
		"seq": 200, "type": "response", "request_seq": 5, "success": true, "command": "variables",
		"body": map[string]any{
			"variables": []any{
				map[string]any{"name": mangledMsg, "value": `"hi world"`, "type": "string", "variablesReference": 0},
			},
		},
	})

	writeFrame(t, dlv.toAdapter, varsResp)

	got := readFrame(t, adapterOut)

	var msg map[string]any
	if err := json.Unmarshal(got, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	v := msg["body"].(map[string]any)["variables"].([]any)[0].(map[string]any)
	if v["name"] != "msg" {
		t.Errorf("var name = %v; want 'msg' (demangled from %s)", v["name"], mangledMsg)
	}

	if v["evaluateName"] != "msg" {
		t.Errorf("evaluateName = %v; want 'msg'", v["evaluateName"])
	}
}

func TestTranslationRewritesEvaluateExpression(t *testing.T) {
	project := buildBackendFixture(t)

	m := loadFixtureMapper(t, project)

	doc, _ := sidecar.ParseFile(filepath.Join(project, ".output", "output.go.sova-debug.json"))

	var mangledMsg string
	for k, v := range doc.Syms {
		if v.Original == "msg" && v.Kind == "local" {
			mangledMsg = k
			break
		}
	}

	if mangledMsg == "" {
		t.Skip("no 'msg' local in sidecar")
	}

	ide, dlv, _ := setupHarness(t, m)
	defer ide.close()
	defer dlv.close()

	req := payload(t, map[string]any{
		"seq": 1, "type": "request", "command": "evaluate",
		"arguments": map[string]any{"expression": "msg + \" trailing\"", "frameId": 1},
	})

	writeFrame(t, ide.toAdapter, req)

	fwd := readFrame(t, dlv.received)

	var fwdMsg map[string]any
	if err := json.Unmarshal(fwd, &fwdMsg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	expr := fwdMsg["arguments"].(map[string]any)["expression"].(string)

	sawAnyMangling := false
	for k, v := range doc.Syms {
		if v.Original == "msg" && v.Kind == "local" && strings.HasPrefix(expr, k+" ") {
			sawAnyMangling = true
			break
		}
	}

	if !sawAnyMangling {
		t.Errorf("forwarded expression = %q; want a mangled 'msg' identifier at the head (any of the sidecar's mangled aliases)", expr)
	}
}

type ideSide struct {
	toAdapter *io.PipeWriter
	pr        *io.PipeReader
}

func (s *ideSide) close() { _ = s.toAdapter.Close(); _ = s.pr.Close() }

type dlvSide struct {
	toAdapter *io.PipeWriter
	received  *syncBuffer
	pr        *io.PipeReader
}

func (s *dlvSide) close() { _ = s.toAdapter.Close(); _ = s.pr.Close() }

func setupHarness(t *testing.T, m *mapping.GoMapper) (ideSide, dlvSide, *syncBuffer) {
	t.Helper()

	adapterOut := &syncBuffer{}

	ideR, ideW := io.Pipe()
	dlvR, dlvW := io.Pipe()
	dlvRecv := &syncBuffer{}

	delve := &rwPair{r: dlvR, w: dlvRecv}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	go func() {
		_ = Run(ctx, Options{
			Reader: ideR,
			Writer: adapterOut,
			Delve:  delve,
			Mapper: m,
			Logger: func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	return ideSide{toAdapter: ideW, pr: ideR}, dlvSide{toAdapter: dlvW, received: dlvRecv, pr: dlvR}, adapterOut
}

func writeFrame(t *testing.T, w io.Writer, payload []byte) {
	t.Helper()
	if err := dap.WriteMessage(w, payload); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readFrame(t *testing.T, buf *syncBuffer) []byte {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	baseline := 0
	for time.Now().Before(deadline) {
		data := buf.Bytes()
		if len(data) > baseline {
			r := bufio.NewReader(bytes.NewReader(data))
			payload, err := dap.ReadMessage(r)
			if err == nil {
				buf.consume(len(data) - r.Buffered())
				return payload
			}

			baseline = len(data)
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("timeout waiting for frame")
	return nil
}

func loadFixtureMapper(t *testing.T, project string) *mapping.GoMapper {
	t.Helper()

	doc, err := sidecar.ParseFile(filepath.Join(project, ".output", "output.go.sova-debug.json"))
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}

	m, err := mapping.NewGo(filepath.Join(project, ".output", "output.go"), doc)
	if err != nil {
		t.Fatalf("mapping.NewGo: %v", err)
	}

	return m
}

func buildBackendFixture(t *testing.T) string {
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

func greet(name: string): string {
    return "hi " + name
}

func main() {
    let msg = greet("world")
    println(msg)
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
