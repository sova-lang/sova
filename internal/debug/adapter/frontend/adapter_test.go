package frontend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

func TestSkeletonHappyPath(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}

	pr, pw := io.Pipe()

	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader:  pr,
			Writer:  adapterOut,
			Browser: fake,
			Logger: func(format string, args ...any) {
				t.Logf("adapter: "+format, args...)
			},
		})
	}()

	initResp := client.request(t, "initialize", map[string]any{"adapterID": "sova-frontend"})
	if !initResp.Success {
		t.Fatalf("initialize failed: %s", initResp.Message)
	}

	var caps dap.Capabilities
	decodeBody(t, initResp.Body, &caps)
	if !caps.SupportsConfigurationDoneRequest {
		t.Errorf("initialize response missing SupportsConfigurationDoneRequest")
	}

	initEvent := client.awaitEvent(t, "initialized")
	if initEvent == nil {
		t.Fatal("no initialized event")
	}

	launchResp := client.request(t, "launch", map[string]any{"url": "http://localhost:1234"})
	if !launchResp.Success {
		t.Fatalf("launch failed: %s", launchResp.Message)
	}

	threadsResp := client.request(t, "threads", nil)
	if !threadsResp.Success {
		t.Fatalf("threads failed: %s", threadsResp.Message)
	}

	var body dap.ThreadsResponseBody
	decodeBody(t, threadsResp.Body, &body)
	if len(body.Threads) != 1 || body.Threads[0].ID != 1 {
		t.Errorf("threads: unexpected body %+v", body)
	}

	disconnectResp := client.request(t, "disconnect", map[string]any{})
	if !disconnectResp.Success {
		t.Fatalf("disconnect failed: %s", disconnectResp.Message)
	}

	terminated := client.awaitEvent(t, "terminated")
	if terminated == nil {
		t.Fatal("no terminated event")
	}

	pw.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("adapter loop: %v", err)
		}

	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not shut down after disconnect")
	}

	got := fake.Events
	wantPrefix := []string{"launch", "navigate:http://localhost:1234", "enableDebugger", "addBinding:__sovaDebugReactiveBinding"}
	for i, w := range wantPrefix {
		if i >= len(got) || got[i] != w {
			t.Errorf("browser call sequence prefix mismatch at %d: got %v want prefix %v", i, got, wantPrefix)
			break
		}
	}

	if got[len(got)-1] != "close" {
		t.Errorf("browser call sequence should end with close: got %v", got)
	}
}

func TestLaunchRejectsMissingURL(t *testing.T) {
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

	resp := client.request(t, "launch", map[string]any{})
	if resp.Success {
		t.Fatal("launch without URL should fail")
	}

	if !strings.Contains(resp.Message, "missingURL") {
		t.Errorf("launch error message = %q, want missingURL", resp.Message)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")

	pw.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not shut down")
	}

	for _, ev := range fake.Events {
		if ev == "launch" {
			t.Errorf("browser was launched despite missing URL: events=%v", fake.Events)
		}
	}
}

func TestUnknownCommandFailsGracefully(t *testing.T) {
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

	resp := client.request(t, "stepBack", map[string]any{"threadId": 1})
	if resp.Success {
		t.Fatal("unsupported command should fail")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")

	pw.Close()
	<-done
}

type testClient struct {
	writer  io.Writer
	adapter *syncBuffer
	seq     int
	drained int

	events  []dap.Event
	pending []dap.Response
	mu      sync.Mutex

	requestTimeout time.Duration
	eventTimeout   time.Duration
}

func newTestClient(w io.Writer, adapter *syncBuffer) *testClient {
	return &testClient{
		writer:         w,
		adapter:        adapter,
		requestTimeout: 4 * time.Second,
		eventTimeout:   2 * time.Second,
	}
}

func (c *testClient) request(t *testing.T, cmd string, args any) dap.Response {
	t.Helper()

	c.seq++

	req := dap.Request{
		Message: dap.Message{Seq: c.seq, Type: "request"},
		Command: cmd,
	}

	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal args: %v", err)
		}

		req.Arguments = raw
	}

	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	if err := dap.WriteMessage(c.writer, payload); err != nil {
		t.Fatalf("write request %q: %v", cmd, err)
	}

	deadline := time.Now().Add(c.requestTimeout)
	for time.Now().Before(deadline) {
		c.drain(t)

		c.mu.Lock()
		for i, r := range c.pending {
			if r.RequestSeq == req.Seq && r.Command == cmd {
				c.pending = append(c.pending[:i], c.pending[i+1:]...)
				c.mu.Unlock()
				return r
			}
		}

		c.mu.Unlock()

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for response to %q", cmd)
	return dap.Response{}
}

func (c *testClient) awaitEvent(t *testing.T, name string) *dap.Event {
	t.Helper()

	deadline := time.Now().Add(c.eventTimeout)
	for time.Now().Before(deadline) {
		c.drain(t)

		c.mu.Lock()
		for i, ev := range c.events {
			if ev.Event == name {
				c.events = append(c.events[:i], c.events[i+1:]...)
				c.mu.Unlock()
				return &ev
			}
		}

		c.mu.Unlock()

		time.Sleep(10 * time.Millisecond)
	}

	return nil
}

func (c *testClient) drain(t *testing.T) {
	t.Helper()

	frames := c.adapter.Frames()
	for i := c.drained; i < len(frames); i++ {
		var head dap.Message
		if err := json.Unmarshal(frames[i], &head); err != nil {
			t.Fatalf("adapter frame %d: bad json: %v", i, err)
		}

		c.mu.Lock()
		switch head.Type {
		case "response":
			var r dap.Response
			if err := json.Unmarshal(frames[i], &r); err != nil {
				c.mu.Unlock()
				t.Fatalf("adapter frame %d: bad response: %v", i, err)
			}

			c.pending = append(c.pending, r)
		case "event":
			var e dap.Event
			if err := json.Unmarshal(frames[i], &e); err != nil {
				c.mu.Unlock()
				t.Fatalf("adapter frame %d: bad event: %v", i, err)
			}

			c.events = append(c.events, e)
		}

		c.mu.Unlock()
	}

	c.drained = len(frames)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Frames() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()

	raw := b.buf.Bytes()
	frames := [][]byte{}
	r := bufio.NewReader(bytes.NewReader(raw))
	for {
		msg, err := dap.ReadMessage(r)
		if err != nil {
			break
		}

		out := make([]byte, len(msg))
		copy(out, msg)
		frames = append(frames, out)
	}

	return frames
}

func decodeBody(t *testing.T, body any, into any) {
	t.Helper()

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}

	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("unmarshal into %T: %v", into, err)
	}
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}
