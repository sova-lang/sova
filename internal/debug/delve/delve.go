package delve

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sync"
	"time"
)

type Client struct {
	cmd     *exec.Cmd
	conn    net.Conn
	reader  *bufio.Reader
	stderrW io.Writer

	mu     sync.Mutex
	closed bool
}

type Options struct {
	Binary string

	ListenHost string

	ListenPort int

	ExtraArgs []string

	Log io.Writer

	LaunchWait time.Duration
}

func Spawn(ctx context.Context, opts Options) (*Client, error) {
	if opts.Binary == "" {
		p, err := exec.LookPath("dlv")
		if err != nil {
			return nil, fmt.Errorf("delve: dlv not on PATH and Options.Binary is empty (auto-install is a later milestone)")
		}

		opts.Binary = p
	}

	host := opts.ListenHost
	if host == "" {
		host = "127.0.0.1"
	}

	listenSpec := fmt.Sprintf("%s:%d", host, opts.ListenPort)
	if opts.ListenPort == 0 {
		listenSpec = fmt.Sprintf("%s:0", host)
	}

	args := append([]string{"dap", "--listen=" + listenSpec, "--log=false"}, opts.ExtraArgs...)

	cmd := exec.CommandContext(ctx, opts.Binary, args...)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("delve: stdout pipe: %w", err)
	}

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("delve: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("delve: start %s: %w", opts.Binary, err)
	}

	wait := opts.LaunchWait
	if wait <= 0 {
		wait = 10 * time.Second
	}

	logSink := opts.Log
	if logSink == nil {
		logSink = io.Discard
	}

	addr, err := readDAPBanner(stdoutPipe, logSink, wait)
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return nil, err
	}

	go func() { _, _ = io.Copy(logSink, stdoutPipe) }()
	go func() { _, _ = io.Copy(logSink, stderrPipe) }()

	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return nil, fmt.Errorf("delve: dial %s: %w", addr, err)
	}

	return &Client{
		cmd:     cmd,
		conn:    conn,
		reader:  bufio.NewReader(conn),
		stderrW: logSink,
	}, nil
}

func (c *Client) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func (c *Client) Reader() *bufio.Reader { return c.reader }

func (c *Client) Write(p []byte) (int, error) {
	return c.conn.Write(p)
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}

	c.closed = true

	var first error
	if c.conn != nil {
		if err := c.conn.Close(); err != nil {
			first = err
		}
	}

	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()

		done := make(chan struct{})
		go func() {
			_, _ = c.cmd.Process.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}

	return first
}

var dapBannerRE = regexp.MustCompile(`DAP server listening at:\s+(\S+)`)

func readDAPBanner(stderr io.Reader, logSink io.Writer, wait time.Duration) (string, error) {
	deadline := time.Now().Add(wait)

	scanner := bufio.NewScanner(stderr)

	done := make(chan struct{})

	var (
		addr string
		serr error
	)

	go func() {
		defer close(done)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = fmt.Fprintln(logSink, line)
			if m := dapBannerRE.FindStringSubmatch(line); m != nil {
				addr = m[1]
				return
			}
		}

		if err := scanner.Err(); err != nil {
			serr = err
		}
	}()

	select {
	case <-done:
		if addr == "" {
			if serr != nil {
				return "", fmt.Errorf("delve: reading stderr: %w", serr)
			}

			return "", errors.New("delve: process exited before announcing DAP port")
		}

		return addr, nil
	case <-time.After(time.Until(deadline)):
		return "", fmt.Errorf("delve: timed out waiting for DAP banner after %s", wait)
	}
}

func PATHDiscoverable() bool {
	_, err := exec.LookPath("dlv")
	return err == nil
}

func Environ() []string { return os.Environ() }
