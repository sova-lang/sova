package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"sova/internal/debug/dap"
)

func TestPureProxyForwardsBothDirections(t *testing.T) {
	idePR, ideToAdapter := io.Pipe()
	adapterOutBuf := &syncBuffer{}

	dlvPR, dlvSideWrite := io.Pipe()
	dlvSideBuf := &syncBuffer{}

	delve := &rwPair{r: dlvPR, w: dlvSideBuf}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: idePR,
			Writer: adapterOutBuf,
			Delve:  delve,
			Logger: func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	initReq := payload(t, dap.Request{
		Message: dap.Message{Seq: 1, Type: "request"}, Command: "initialize",
		Arguments: rawJSON(t, map[string]any{"adapterID": "dlv"}),
	})

	if err := dap.WriteMessage(ideToAdapter, initReq); err != nil {
		t.Fatalf("write initialize: %v", err)
	}

	got := waitDlvFrame(t, dlvSideBuf, 2*time.Second)
	if !bytes.Equal(got, initReq) {
		t.Errorf("dlv side received %s; want %s", got, initReq)
	}

	initResp := payload(t, dap.Response{
		Seq: 100, Type: "response", RequestSeq: 1, Success: true,
		Command: "initialize",
		Body:    dap.Capabilities{SupportsConfigurationDoneRequest: true},
	})

	if err := dap.WriteMessage(dlvSideWrite, initResp); err != nil {
		t.Fatalf("write initialize resp: %v", err)
	}

	gotResp := waitIDEFrame(t, adapterOutBuf, 2*time.Second)
	if !bytes.Equal(gotResp, initResp) {
		t.Errorf("IDE received %s; want %s", gotResp, initResp)
	}

	disc := payload(t, dap.Request{
		Message: dap.Message{Seq: 2, Type: "request"}, Command: "disconnect",
		Arguments: rawJSON(t, map[string]any{}),
	})

	if err := dap.WriteMessage(ideToAdapter, disc); err != nil {
		t.Fatalf("write disconnect: %v", err)
	}

	waitDlvFrame(t, dlvSideBuf, 2*time.Second)

	discResp := payload(t, dap.Response{
		Seq: 101, Type: "response", RequestSeq: 2, Success: true, Command: "disconnect",
	})

	if err := dap.WriteMessage(dlvSideWrite, discResp); err != nil {
		t.Fatalf("write disconnect resp: %v", err)
	}

	_ = dlvSideWrite.Close()
	_ = ideToAdapter.Close()

	select {
	case err := <-done:
		if err != nil && err != io.EOF && err != context.Canceled {
			t.Fatalf("adapter Run: %v", err)
		}

	case <-time.After(3 * time.Second):
		t.Fatal("adapter did not shut down after disconnect")
	}
}

func TestRunRejectsMissingDelve(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()

	err := Run(context.Background(), Options{Reader: pr, Writer: &syncBuffer{}})
	if err == nil || err.Error() != "backend: Delve is required" {
		t.Fatalf("want required-Delve error, got %v", err)
	}
}

type rwPair struct {
	r io.Reader
	w io.Writer
}

func (p *rwPair) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *rwPair) Write(b []byte) (int, error) { return p.w.Write(b) }

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Read(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()

	out := make([]byte, b.buf.Len())
	copy(out, b.buf.Bytes())
	return out
}

func (b *syncBuffer) consume(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if n <= 0 {
		return
	}

	if n > b.buf.Len() {
		n = b.buf.Len()
	}

	b.buf.Next(n)
}

func payload(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return raw
}

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return raw
}

func waitDlvFrame(t *testing.T, buf *syncBuffer, timeout time.Duration) []byte {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r := bufio.NewReader(bytes.NewReader(buf.Bytes()))

		payload, err := dap.ReadMessage(r)
		if err == nil {
			return payload
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("timeout waiting for dlv-side frame")
	return nil
}

func waitIDEFrame(t *testing.T, buf *syncBuffer, timeout time.Duration) []byte {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r := bufio.NewReader(bytes.NewReader(buf.Bytes()))

		payload, err := dap.ReadMessage(r)
		if err == nil {
			return payload
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("timeout waiting for IDE-side frame")
	return nil
}
