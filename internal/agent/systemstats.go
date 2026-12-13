package agent

import (
	"context"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

const (
	systemStatsTimeout = 5 * time.Second
	maxSystemStatText  = 128
)

type cpuCounters struct {
	idle  uint64
	total uint64
}

type systemSampler struct {
	cpuModel  string
	osVersion string
	previous  cpuCounters
	haveCPU   bool
}

func (s *systemSampler) darwinCPU(ctx context.Context, sample func(context.Context) *float64) *float64 {
	if ctx.Err() != nil {
		return nil
	}
	value := sample(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return value
}

func (s *systemSampler) setStatic(cpuModel, osVersion string) {
	if s.cpuModel == "" {
		s.cpuModel = cleanSystemStatText(cpuModel)
	}
	if s.osVersion == "" {
		s.osVersion = cleanSystemStatText(osVersion)
	}
}

func (s *systemSampler) baseStats() protocol.SystemStats {
	return protocol.SystemStats{
		CPUModel:    s.cpuModel,
		LogicalCPUs: runtime.NumCPU(),
		OSVersion:   s.osVersion,
	}
}

func (s *systemSampler) cpuPercent(current cpuCounters) *float64 {
	previous, havePrevious := s.previous, s.haveCPU
	s.previous, s.haveCPU = current, true
	if !havePrevious || current.total <= previous.total || current.idle < previous.idle {
		return nil
	}
	total := current.total - previous.total
	idle := current.idle - previous.idle
	if idle > total {
		idle = total
	}
	percent := 100 * (1 - float64(idle)/float64(total))
	if percent < 0 {
		percent = 0
	} else if percent > 100 {
		percent = 100
	}
	return &percent
}

func cleanSystemStatText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if len(value) <= maxSystemStatText {
		return value
	}
	end := maxSystemStatText
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return strings.TrimSpace(value[:end])
}

func systemStatsContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, systemStatsTimeout)
}
