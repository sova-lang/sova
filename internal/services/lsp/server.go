package lsp

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"sova/internal/services/compiler"
)

type Server struct {
	noopServer

	logger *zap.Logger
	conn   jsonrpc2.Conn
	client protocol.Client

	session *Session

	mu       sync.Mutex
	shutdown bool

	diagMu           sync.Mutex
	publishedURIs    map[string]struct{}
	diagnosticsDelay time.Duration
	diagnosticsDone  func(snapshotID int64)

	parseCache *compiler.ParseCache
	files      *fileCache
	config     *settingsStore

	pullDiagnostics   atomic.Bool
	workspaceLoaded   atomic.Bool
	diagnosticRefresh atomic.Bool

	tokenResults   tokenResultCache
	completionDocs completionDocs

	terminate func(code int)
}

func ServeStdio(ctx context.Context, logSink io.Writer) error {
	stream := jsonrpc2.NewStream(stdioReadWriteCloser{})
	return serveStream(ctx, stream, logSink)
}

func serveStream(ctx context.Context, stream jsonrpc2.Stream, logSink io.Writer) error {
	logger := buildLogger(logSink)
	defer logger.Sync()

	return newServer(jsonrpc2.NewConn(stream), logger).serve(ctx)
}

func newServer(conn jsonrpc2.Conn, logger *zap.Logger) *Server {
	srv := &Server{
		logger:           logger,
		conn:             conn,
		client:           protocol.ClientDispatcher(conn, logger.Named("client")),
		terminate:        defaultTerminate,
		diagnosticsDelay: defaultDiagnosticsDelay,
		parseCache:       compiler.NewParseCache(),
		files:            newFileCache(),
		config:           &settingsStore{current: defaultSettings()},
	}

	srv.session = NewSession(srv.client, logger.Named("session"))
	return srv
}

func (s *Server) serve(ctx context.Context) error {
	handler := newDispatcher(protocol.ServerHandler(s, jsonrpc2.MethodNotFoundHandler), s.extensions())
	handler.onInitialize = s.noteInitializeParams
	handler.capabilities = s.initializeCapabilities
	s.conn.Go(ctx, handler.handle)
	<-s.conn.Done()
	if err := s.conn.Err(); err != nil && err != io.EOF {
		return fmt.Errorf("jsonrpc connection: %w", err)
	}

	return nil
}

var defaultTerminate = os.Exit

const defaultDiagnosticsDelay = 250 * time.Millisecond

type stdioReadWriteCloser struct{}

func (stdioReadWriteCloser) Read(p []byte) (int, error) { return os.Stdin.Read(p) }

func (stdioReadWriteCloser) Write(p []byte) (int, error) { return os.Stdout.Write(p) }

func (stdioReadWriteCloser) Close() error { return nil }

func buildLogger(sink io.Writer) *zap.Logger {
	if sink == nil || sink == io.Discard {
		return zap.NewNop()
	}

	encCfg := zap.NewProductionEncoderConfig()
	enc := zapcore.NewJSONEncoder(encCfg)
	core := zapcore.NewCore(enc, zapcore.AddSync(sink), zap.InfoLevel)
	return zap.New(core)
}
