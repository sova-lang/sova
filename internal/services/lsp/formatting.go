package lsp

import (
	"context"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/services/fmtsrv"
)

func (s *Server) Formatting(ctx context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
	return s.formatDocument(params.TextDocument.URI, nil)
}

func (s *Server) RangeFormatting(ctx context.Context, params *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
	first, last := int(params.Range.Start.Line), int(params.Range.End.Line)
	if params.Range.End.Character == 0 && last > first {
		last--
	}

	return s.formatDocument(params.TextDocument.URI, func(fromStart, fromEnd int) bool {
		if fromStart == fromEnd {
			return fromStart >= first && fromStart <= last+1
		}

		return fromStart <= last && fromEnd-1 >= first
	})
}

func (s *Server) formatDocument(docURI uri.URI, keep func(fromStart, fromEnd int) bool) ([]protocol.TextEdit, error) {
	snap, release := s.session.Acquire()
	defer release()
	if snap == nil {
		return nil, nil
	}

	src, ok := snap.ReadFile(docURI)
	if !ok {
		return nil, nil
	}

	formatted, err := fmtsrv.Source(src)
	if err != nil {
		s.logger.Debug("formatting: source has parse errors; skipping")
		return nil, nil
	}

	if formatted == src {
		return nil, nil
	}

	return formattingEdits(src, formatted, keep), nil
}
