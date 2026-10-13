package lsp

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

func TestDispatcherCancelsInflightRequest(t *testing.T) {
	started := make(chan struct{})
	inner := func(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
		close(started)
		<-ctx.Done()
		return reply(ctx, "late", nil)
	}

	d := newDispatcher(inner, nil)
	replied := make(chan error, 1)
	reply := func(_ context.Context, _ interface{}, err error) error {
		replied <- err
		return nil
	}

	call, err := jsonrpc2.NewCall(jsonrpc2.NewNumberID(7), protocol.MethodTextDocumentHover, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := d.handle(context.Background(), reply, call); err != nil {
		t.Fatal(err)
	}

	<-started
	cancel, err := jsonrpc2.NewNotification(protocol.MethodCancelRequest, map[string]any{"id": 7})
	if err != nil {
		t.Fatal(err)
	}

	if err := d.handle(context.Background(), func(context.Context, interface{}, error) error { return nil }, cancel); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-replied:
		if !errors.Is(err, protocol.ErrRequestCancelled) {
			t.Fatalf("want ErrRequestCancelled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled request never replied")
	}
}

func TestDispatcherRunsRequestsConcurrently(t *testing.T) {
	release := make(chan struct{})
	inner := func(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
		if req.Method() == protocol.MethodTextDocumentHover {
			<-release
		}

		return reply(ctx, nil, nil)
	}

	d := newDispatcher(inner, nil)
	done := make(chan string, 2)
	replyFor := func(name string) jsonrpc2.Replier {
		return func(context.Context, interface{}, error) error {
			done <- name
			return nil
		}
	}

	slow, _ := jsonrpc2.NewCall(jsonrpc2.NewNumberID(1), protocol.MethodTextDocumentHover, nil)
	fast, _ := jsonrpc2.NewCall(jsonrpc2.NewNumberID(2), protocol.MethodTextDocumentDefinition, nil)
	_ = d.handle(context.Background(), replyFor("slow"), slow)
	_ = d.handle(context.Background(), replyFor("fast"), fast)

	select {
	case name := <-done:
		if name != "fast" {
			t.Fatalf("want fast request to finish first, got %s", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fast request blocked behind slow request")
	}

	close(release)
	<-done
}
