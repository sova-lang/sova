package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
	"go.uber.org/zap"
)

func TestPullDiagnosticsForOpenDocuments(t *testing.T) {
	root := t.TempDir()
	doc := uri.URI("file://" + filepath.ToSlash(filepath.Join(root, "main.sova")))
	clientSide, serverSide := newPipeDuplex()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	done := make(chan int64, 16)
	srv := newServer(jsonrpc2.NewConn(jsonrpc2.NewStream(serverSide)), zap.NewNop())
	srv.terminate = func(int) {}
	srv.diagnosticsDelay = 0
	srv.diagnosticsDone = func(id int64) { done <- id }
	go func() { _ = srv.serve(ctx) }()

	var mu sync.Mutex
	pushed := map[uri.URI][]protocol.Diagnostic{}
	refreshes := 0
	conn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide))
	conn.Go(ctx, func(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method() {
		case protocol.MethodTextDocumentPublishDiagnostics:
			var params protocol.PublishDiagnosticsParams
			_ = json.Unmarshal(req.Params(), &params)
			pushed[params.URI] = params.Diagnostics
		case "workspace/diagnostic/refresh":
			refreshes++
		}

		return reply(ctx, nil, nil)
	})

	var init struct {
		Capabilities map[string]any `json:"capabilities"`
	}

	raw := json.RawMessage(`{"rootUri":"` + "file://" + filepath.ToSlash(root) + `","capabilities":{"textDocument":{"diagnostic":{}},"workspace":{"diagnostics":{"refreshSupport":true}}}}`)
	if _, err := conn.Call(ctx, protocol.MethodInitialize, raw, &init); err != nil {
		t.Fatal(err)
	}

	if init.Capabilities["diagnosticProvider"] == nil {
		t.Fatalf("diagnosticProvider not advertised: %v", init.Capabilities)
	}

	_ = conn.Notify(ctx, protocol.MethodTextDocumentDidOpen, &protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{
		URI: doc, LanguageID: "sova", Version: 1, Text: "on shared\n\nfunc main() {\n    missing()\n}\n",
	}})
	<-done
	_, _ = conn.Call(ctx, "sova/barrier", nil, nil)

	var report documentDiagnosticReport
	if _, err := conn.Call(ctx, "textDocument/diagnostic", &documentDiagnosticParams{TextDocument: protocol.TextDocumentIdentifier{URI: doc}}, &report); err != nil {
		t.Fatal(err)
	}

	if report.Kind != "full" || len(report.Items) == 0 || !strings.Contains(report.Items[0].Message, "missing") {
		t.Fatalf("unexpected pull report: %+v", report)
	}

	var again documentDiagnosticReport
	params := &documentDiagnosticParams{TextDocument: protocol.TextDocumentIdentifier{URI: doc}, PreviousResultID: report.ResultID}
	if _, err := conn.Call(ctx, "textDocument/diagnostic", params, &again); err != nil || again.Kind != "unchanged" {
		t.Fatalf("second pull should be unchanged, got %+v (%v)", again, err)
	}

	mu.Lock()
	openPushed := len(pushed[doc])
	mu.Unlock()
	if openPushed != 0 {
		t.Fatalf("open document must not be pushed in pull mode, got %d items", openPushed)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		seen := refreshes
		mu.Unlock()
		if seen > 0 {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("expected workspace/diagnostic/refresh after the check")
}
