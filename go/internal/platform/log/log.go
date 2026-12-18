// Package log builds the structured logger of the process.
package log

import (
	"io"
	"log/slog"
	"strings"
)

// New returns a JSON logger that writes one object per line with the fields
// time, level (lower case), msg and any attributes, like the Node server.
func New(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.LevelKey {
				return slog.String(slog.LevelKey, strings.ToLower(a.Value.String()))
			}
			return a
		},
	}))
}
