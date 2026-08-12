package logging

import (
	"context"
	"io"
	"log/slog"
)

func New(writer io.Writer, options *slog.HandlerOptions) *slog.Logger {
	return slog.New(&redactingHandler{
		Handler: slog.NewJSONHandler(writer, options),
	})
}

type redactingHandler struct {
	slog.Handler
	rejectAttrs bool
}

func (handler *redactingHandler) Handle(ctx context.Context, record slog.Record) error {
	redacted := slog.NewRecord(record.Time, record.Level, Redact(record.Message), record.PC)
	if !handler.rejectAttrs {
		record.Attrs(func(attr slog.Attr) bool {
			if attr = redactAttr(attr); !attr.Equal(slog.Attr{}) {
				redacted.AddAttrs(attr)
			}
			return true
		})
	}
	return handler.Handler.Handle(ctx, redacted)
}

func (handler *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if handler.rejectAttrs {
		return handler
	}
	redacted := make([]slog.Attr, 0, len(attrs))
	for _, attr := range attrs {
		if attr = redactAttr(attr); !attr.Equal(slog.Attr{}) {
			redacted = append(redacted, attr)
		}
	}
	return &redactingHandler{Handler: handler.Handler.WithAttrs(redacted)}
}

func (handler *redactingHandler) WithGroup(name string) slog.Handler {
	if handler.rejectAttrs || isSensitiveKey(name) {
		return &redactingHandler{Handler: handler.Handler, rejectAttrs: true}
	}
	return &redactingHandler{Handler: handler.Handler.WithGroup(name)}
}
