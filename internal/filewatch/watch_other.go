//go:build !linux

package filewatch

import (
	"context"
	"errors"
	"log/slog"
)

// Watch is not available off Linux.
func Watch(context.Context, string, string, *slog.Logger) (<-chan Event, error) {
	return nil, errors.New("file watching needs Linux inotify")
}
