package lsp

import (
	"context"
	"io"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

func TestInitializeAdvertisesExtensionCapabilities(t *testing.T) {
	restore := withTerminate(func(int) {})
	defer restore()

	clientSide, serverSide := newPipeDuplex()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { _ = serveStream(ctx, jsonrpc2.NewStream(serverSide), io.Discard) }()

	conn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide))
	conn.Go(ctx, jsonrpc2.MethodNotFoundHandler)
	var result struct {
		Capabilities map[string]any `json:"capabilities"`
	}

	if _, err := conn.Call(ctx, protocol.MethodInitialize, &protocol.InitializeParams{}, &result); err != nil {
		t.Fatal(err)
	}

	for key := range extensionCapabilities {
		if result.Capabilities[key] != true {
			t.Errorf("capability %s missing: %v", key, result.Capabilities[key])
		}
	}

	if result.Capabilities["hoverProvider"] != true {
		t.Errorf("regular capabilities lost: %v", result.Capabilities)
	}
}
