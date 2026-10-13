package lsp

import (
	"context"
	"encoding/json"
	"sync"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

var orderedCalls = map[string]bool{
	protocol.MethodInitialize: true,
	protocol.MethodShutdown:   true,
}

type dispatcher struct {
	inner jsonrpc2.Handler

	mu       sync.Mutex
	inflight map[jsonrpc2.ID]context.CancelFunc
}

func newDispatcher(inner jsonrpc2.Handler) *dispatcher {
	return &dispatcher{inner: inner, inflight: map[jsonrpc2.ID]context.CancelFunc{}}
}

func (d *dispatcher) handle(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
	if req.Method() == protocol.MethodCancelRequest {
		d.cancel(req.Params())
		return nil
	}

	call, isCall := req.(*jsonrpc2.Call)
	if !isCall || orderedCalls[req.Method()] {
		return d.inner(ctx, reply, req)
	}

	key := call.ID()
	reqCtx, cancel := context.WithCancel(ctx)
	d.mu.Lock()
	d.inflight[key] = cancel
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.inflight, key)
			d.mu.Unlock()
			cancel()
		}()

		cancellable := func(_ context.Context, result interface{}, err error) error {
			if reqCtx.Err() != nil && err == nil {
				result, err = nil, protocol.ErrRequestCancelled
			}

			return reply(ctx, result, err)
		}

		_ = d.inner(reqCtx, cancellable, req)
	}()

	return nil
}

func (d *dispatcher) cancel(raw json.RawMessage) {
	var params struct {
		ID json.RawMessage `json:"id"`
	}

	if err := json.Unmarshal(raw, &params); err != nil || len(params.ID) == 0 {
		return
	}

	var key jsonrpc2.ID
	var number int64
	var name string
	if err := json.Unmarshal(params.ID, &number); err == nil {
		key = jsonrpc2.NewNumberID(int32(number))
	} else if err := json.Unmarshal(params.ID, &name); err == nil {
		key = jsonrpc2.NewStringID(name)
	} else {
		return
	}

	d.mu.Lock()
	cancel, ok := d.inflight[key]
	d.mu.Unlock()
	if ok {
		cancel()
	}
}
