// Package logging builds the structured logger of the process.
package logging

import (
	"context"
	"io"
	"log/slog"
	"strings"
)

// New returns a JSON logger that writes one object per line with the fields
// time (ISO 8601, UTC, milliseconds), level (lower case), msg and any
// attributes, like the Node server. Warn and error lines go to stderr, the
// rest to stdout.
func New(stdout, stderr io.Writer, level slog.Level) *slog.Logger {
	return slog.New(split{
		out: slog.NewJSONHandler(stdout, options(level)),
		err: slog.NewJSONHandler(stderr, options(level)),
	})
}

func options(level slog.Level) *slog.HandlerOptions {
	return &slog.HandlerOptions{Level: level, ReplaceAttr: replace}
}

func replace(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.LevelKey:
		return slog.String(slog.LevelKey, strings.ToLower(a.Value.String()))
	case slog.TimeKey:
		return slog.String(slog.TimeKey, a.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	return a
}

// split sends records of level warn and above to err, the others to out.
type split struct {
	out, err slog.Handler
}

func (s split) pick(level slog.Level) slog.Handler {
	if level >= slog.LevelWarn {
		return s.err
	}
	return s.out
}

func (s split) Enabled(ctx context.Context, level slog.Level) bool {
	return s.pick(level).Enabled(ctx, level)
}

func (s split) Handle(ctx context.Context, r slog.Record) error {
	return s.pick(r.Level).Handle(ctx, r)
}

func (s split) WithAttrs(attrs []slog.Attr) slog.Handler {
	return split{out: s.out.WithAttrs(attrs), err: s.err.WithAttrs(attrs)}
}

func (s split) WithGroup(name string) slog.Handler {
	return split{out: s.out.WithGroup(name), err: s.err.WithGroup(name)}
}
