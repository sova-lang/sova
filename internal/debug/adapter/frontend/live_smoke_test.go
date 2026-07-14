//go:build livesmoke

package frontend

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

// TestLiveChromiumEndToEnd spawns a real Chromium via rod, drives
// it through initialize/launch/setBreakpoints/disconnect against
// a tiny hand-served page, and asserts the CDP round-trip works.
//
// Requires Chromium on PATH. Gated behind the 'livesmoke' build
// tag so CI without a headless browser installed doesn't hang.
// Run manually:
//
//	go test ./internal/debug/adapter/frontend/... -tags=livesmoke -run TestLiveChromiumEndToEnd -v
func TestLiveChromiumEndToEnd(t *testing.T) {
	if _, err := findChromium(); err != nil {
		t.Skipf("no chromium/chrome on PATH: %v (this test refuses to trigger rod's auto-download in a smoke run)", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	defer ln.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`<!doctype html><html><body><h1>sova live smoke</h1></body></html>`))
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	url := fmt.Sprintf("http://%s/", ln.Addr())

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)
	client.requestTimeout = 45 * time.Second
	client.eventTimeout = 15 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: pr,
			Writer: adapterOut,
			NewBrowser: func(headless bool) browser.Browser {
				return browser.NewRod(browser.Options{Headless: headless})
			},
			Logger: func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	initResp := client.request(t, "initialize", nil)
	if !initResp.Success {
		t.Fatalf("initialize failed: %s", initResp.Message)
	}

	client.awaitEvent(t, "initialized")

	launchResp := client.request(t, "launch", map[string]any{
		"url":      url,
		"headless": true,
	})
	if !launchResp.Success {
		t.Fatalf("launch failed against %s: %s", url, launchResp.Message)
	}

	threads := client.request(t, "threads", nil)
	if !threads.Success {
		t.Fatalf("threads failed: %s", threads.Message)
	}

	disconnectResp := client.request(t, "disconnect", map[string]any{})
	if !disconnectResp.Success {
		t.Fatalf("disconnect failed: %s", disconnectResp.Message)
	}

	client.awaitEvent(t, "terminated")

	pw.Close()

	select {
	case err := <-done:
		if err != nil && err != context.Canceled {
			t.Fatalf("adapter loop: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("adapter did not shut down after disconnect")
	}
}

func findChromium() (string, error) {
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}

	return "", fmt.Errorf("no chromium binary on PATH")
}
