package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestWriteReadRoundTrip(t *testing.T) {
	var buf bytes.Buffer

	payload, err := json.Marshal(Response{
		Seq:        3,
		Type:       "response",
		RequestSeq: 1,
		Success:    true,
		Command:    "initialize",
		Body:       Capabilities{SupportsConfigurationDoneRequest: true},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if err := WriteMessage(&buf, payload); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := ReadMessage(bufio.NewReader(&buf))
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	if string(got) != string(payload) {
		t.Errorf("payload changed: %s vs %s", got, payload)
	}
}

func TestReadRejectsMissingContentLength(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("Cookie: nope\r\n\r\nBODY"))
	if _, err := ReadMessage(r); err == nil {
		t.Fatal("expected error for missing Content-Length")
	}
}

func TestReadTolleratesExtraHeaders(t *testing.T) {
	body := []byte(`{"seq":1,"type":"request","command":"threads"}`)

	frame := "Content-Length: " + itoa(len(body)) + "\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n"
	frame += string(body)

	got, err := ReadMessage(bufio.NewReader(strings.NewReader(frame)))
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	if string(got) != string(body) {
		t.Errorf("body mismatch: %s vs %s", got, body)
	}
}

func TestReadReturnsEOFOnEmpty(t *testing.T) {
	if _, err := ReadMessage(bufio.NewReader(strings.NewReader(""))); err != io.EOF {
		t.Fatalf("want EOF, got %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}

	var b [20]byte

	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}

	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}

	if neg {
		i--
		b[i] = '-'
	}

	return string(b[i:])
}
