// Package logging carries a logger in a context, so that every line about one run can be told from the others.
package logging

import (
	"context"
	"log/slog"
)

type key struct{}

func With(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, key{}, logger)
}

// From returns fallback when ctx carries no logger.
func From(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if logger, ok := ctx.Value(key{}).(*slog.Logger); ok {
		return logger
	}
	return fallback
}
