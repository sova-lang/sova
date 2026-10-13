package lsp

import (
	"context"
	"fmt"
	"sync/atomic"

	"go.lsp.dev/protocol"
)

var progressSeq atomic.Int64

type progressReporter struct {
	s     *Server
	token *protocol.ProgressToken
}

func (s *Server) beginProgress(ctx context.Context, title string) *progressReporter {
	caps := s.session.ClientCapabilities()
	if caps.Window == nil || !caps.Window.WorkDoneProgress {
		return nil
	}

	token := protocol.NewProgressToken(fmt.Sprintf("sova-%d", progressSeq.Add(1)))
	if err := s.client.WorkDoneProgressCreate(ctx, &protocol.WorkDoneProgressCreateParams{Token: *token}); err != nil {
		return nil
	}

	_ = s.client.Progress(ctx, &protocol.ProgressParams{Token: *token, Value: &protocol.WorkDoneProgressBegin{
		Kind:  protocol.WorkDoneProgressKindBegin,
		Title: title,
	}})
	return &progressReporter{s: s, token: token}
}

func (p *progressReporter) end(ctx context.Context, message string) {
	if p == nil {
		return
	}

	_ = p.s.client.Progress(ctx, &protocol.ProgressParams{Token: *p.token, Value: &protocol.WorkDoneProgressEnd{
		Kind:    protocol.WorkDoneProgressKindEnd,
		Message: message,
	}})
}
