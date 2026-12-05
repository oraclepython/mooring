//go:build !linux

package leasewatch

import (
	"context"
	"errors"
	"log/slog"
)

func watch(context.Context, string, string, *slog.Logger) (events, error) {
	return nil, errors.New("watching dhcpd.leases needs Linux inotify")
}
