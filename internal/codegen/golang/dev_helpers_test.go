package golang

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const devHelpersHarness = `package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fetch(t *testing.T, mux *http.ServeMux, path string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	body, _ := io.ReadAll(recorder.Result().Body)
	return recorder.Result().StatusCode, string(body)
}

func TestDisabledOutsideDevMode(t *testing.T) {
	t.Setenv("SOVA_DEV", "")
	if __sovaDevServeMaybe(http.NewServeMux()) {
		t.Fatal("dev endpoints registered without SOVA_DEV=1")
	}
}

func TestServesNamedBundleWithoutLiveReload(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "spike.js")
	if err := os.WriteFile(bundle, []byte("globalThis.marker = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOVA_DEV", "1")
	t.Setenv("SOVA_DEV_BUNDLE", bundle)
	t.Setenv("SOVA_RELOAD_SIGFILE", "")
	t.Setenv("SOVA_WEB_DIR", filepath.Join(dir, "web"))

	mux := http.NewServeMux()
	if !__sovaDevServeMaybe(mux) {
		t.Fatal("dev endpoints not registered")
	}

	status, body := fetch(t, mux, "/__sova/runtime.js")
	if status != http.StatusOK || !strings.Contains(body, "marker") {
		t.Fatalf("bundle: status %d body %q", status, body)
	}

	status, body = fetch(t, mux, "/")
	if status != http.StatusOK || !strings.Contains(body, "/__sova/runtime.js") {
		t.Fatalf("shell: status %d body %q", status, body)
	}
	if strings.Contains(body, "__sova/dev/sse") {
		t.Fatal("live reload snippet served although no reload signal file is set")
	}

	status, _ = fetch(t, mux, "/api/unknown")
	if status != http.StatusNotFound {
		t.Fatalf("api path fell through to the shell: status %d", status)
	}
}

func TestInjectsLiveReloadIntoCustomShell(t *testing.T) {
	dir := t.TempDir()
	web := filepath.Join(dir, "web")
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	shell := "<!doctype html><html><body><main id=\"root\"></main><script type=\"module\" src=\"/__sova/runtime.js\"></script></body></html>"
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte(shell), 0o644); err != nil {
		t.Fatal(err)
	}
	signal := filepath.Join(dir, "reload.sig")
	if err := os.WriteFile(signal, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOVA_DEV", "1")
	t.Setenv("SOVA_DEV_BUNDLE", filepath.Join(dir, "spike.js"))
	t.Setenv("SOVA_RELOAD_SIGFILE", signal)
	t.Setenv("SOVA_WEB_DIR", web)

	mux := http.NewServeMux()
	__sovaDevServeMaybe(mux)

	status, body := fetch(t, mux, "/some/deep/link")
	if status != http.StatusOK || !strings.Contains(body, "id=\"root\"") {
		t.Fatalf("custom shell: status %d body %q", status, body)
	}
	if !strings.Contains(body, "__sova/dev/sse") {
		t.Fatal("live reload snippet missing in dev mode")
	}
}
`

func TestDevHelpersServeTheFrontend(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}

	dir := t.TempDir()
	files := map[string]string{
		"go.mod":              "module devhelpers\n\ngo 1.22\n",
		"dev_helpers.go":      devHelpersTemplate,
		"dev_helpers_test.go": devHelpersHarness,
		"main.go":             "package main\n\nfunc main() {}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dev helper harness failed: %v\n%s", err, out)
	}

	if !strings.Contains(string(out), "ok") {
		t.Fatalf("dev helper harness ran no tests:\n%s", out)
	}
}
