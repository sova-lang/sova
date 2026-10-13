package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
	"go.uber.org/zap"
)

func TestWorkspaceLoadReportsProgress(t *testing.T) {
	root := t.TempDir()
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
	var events []string
	conn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide))
	conn.Go(ctx, func(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
		mu.Lock()
		switch req.Method() {
		case protocol.MethodWorkDoneProgressCreate:
			events = append(events, "create")
		case protocol.MethodProgress:
			var params struct {
				Value struct {
					Kind string `json:"kind"`
				} `json:"value"`
			}

			_ = json.Unmarshal(req.Params(), &params)
			events = append(events, params.Value.Kind)
		}
		mu.Unlock()
		return reply(ctx, nil, nil)
	})

	caps := protocol.ClientCapabilities{Window: &protocol.WindowClientCapabilities{WorkDoneProgress: true}}
	var init protocol.InitializeResult
	if _, err := conn.Call(ctx, protocol.MethodInitialize, &protocol.InitializeParams{RootURI: uri.URI("file://" + filepath.ToSlash(root)), Capabilities: caps}, &init); err != nil {
		t.Fatal(err)
	}

	_ = conn.Notify(ctx, protocol.MethodTextDocumentDidOpen, &protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{
		URI: uri.URI("file://" + filepath.ToSlash(filepath.Join(root, "main.sova"))), LanguageID: "sova", Version: 1, Text: "on shared\n\nfunc main() {}\n",
	}})
	<-done
	_, _ = conn.Call(ctx, "sova/barrier", nil, nil)

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 || events[0] != "create" || events[1] != "begin" || events[2] != "end" {
		t.Fatalf("want create, begin, end; got %v", events)
	}
}
