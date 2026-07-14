package dap

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ReadMessage reads one DAP frame off r. The wire format is a
// tiny subset of HTTP: one or more header lines terminated by an
// empty line, then a JSON body of exactly Content-Length bytes.
// Only Content-Length is honoured; other headers are tolerated
// and ignored to stay forward-compatible.
func ReadMessage(r *bufio.Reader) ([]byte, error) {
	length := -1

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}

		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}

		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, fmt.Errorf("dap: malformed header line %q", line)
		}

		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		if strings.EqualFold(key, "Content-Length") {
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("dap: bad Content-Length %q: %w", val, err)
			}

			length = n
		}
	}

	if length < 0 {
		return nil, errors.New("dap: missing Content-Length header")
	}

	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}

	return body, nil
}

// WriteMessage frames payload as a DAP wire message and writes it
// to w. Nothing about content is inspected — callers marshal the
// JSON body themselves and pass the bytes through unchanged.
func WriteMessage(w io.Writer, payload []byte) error {
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))
	if _, err := io.WriteString(w, header); err != nil {
		return err
	}

	_, err := w.Write(payload)
	return err
}
