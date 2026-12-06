package report

import (
	"bytes"
	"context"
	"log/slog"
)

// Handler passes every record on to the log and sends the errors (level
// Error and above) as reports too.
func Handler(inner slog.Handler, reporter *Reporter) slog.Handler {
	return &handler{inner: inner, reporter: reporter}
}

type handler struct {
	inner    slog.Handler
	reporter *Reporter
	attrs    []slog.Attr
}

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	err := h.inner.Handle(ctx, record)
	if record.Level >= slog.LevelError && h.reporter != nil {
		// The record alone, as the log writes it, for the report.
		var line bytes.Buffer
		text := slog.NewTextHandler(&line, nil).WithAttrs(h.attrs)
		_ = text.Handle(ctx, record)
		h.reporter.Error(record.Message, line.String())
	}
	return err
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &handler{inner: h.inner.WithAttrs(attrs), reporter: h.reporter, attrs: append(append([]slog.Attr(nil), h.attrs...), attrs...)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{inner: h.inner.WithGroup(name), reporter: h.reporter, attrs: h.attrs}
}
