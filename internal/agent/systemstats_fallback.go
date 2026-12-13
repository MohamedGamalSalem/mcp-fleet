//go:build !darwin && !windows && !linux

package agent

import (
	"context"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func newSystemSampler() func(context.Context) *protocol.SystemStats {
	return func(context.Context) *protocol.SystemStats { return nil }
}
