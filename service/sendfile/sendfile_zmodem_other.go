//go:build !windows

package sendfile

import (
	"context"
	"time"

	"ssh-bridge-v5/core/bridge"
)

func sendZmodem(ctx context.Context, ch *bridge.SerialChannel, payload []byte, filename string, timeout time.Duration, m *Manager) error {
	_ = ctx
	_ = ch
	_ = payload
	_ = filename
	_ = timeout
	_ = m
	return ErrZmodemUnsupported
}
