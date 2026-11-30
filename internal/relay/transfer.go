package relay

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

type transferIn struct {
	FromMachine string `json:"from_machine" jsonschema:"source machine name"`
	ToMachine   string `json:"to_machine" jsonschema:"destination machine name"`
	FromPath    string `json:"from_path" jsonschema:"source file path"`
	ToPath      string `json:"to_path" jsonschema:"destination file path"`
	Mode        string `json:"mode,omitempty" jsonschema:"relay or p2p; only relay is implemented"`
}

func (s *Server) toolTransfer(ctx context.Context, req *mcp.CallToolRequest, in transferIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.FromMachine, CapTransfer); err != nil {
		return nil, nil, err
	}
	if err := s.authorize(ctx, req, in.ToMachine, CapTransfer); err != nil {
		return nil, nil, err
	}
	mode := in.Mode
	if mode == "" {
		mode = protocol.TransferModeRelay
	}
	if mode == protocol.TransferModeP2P {
		return nil, nil, fmt.Errorf("mode %q is not implemented; v0.1 streams through the relay", mode)
	}
	if mode != protocol.TransferModeRelay {
		return nil, nil, fmt.Errorf("unknown transfer mode %q", mode)
	}
	if err := s.ensureActive(in.FromMachine); err != nil {
		return nil, nil, err
	}
	if err := s.ensureActive(in.ToMachine); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	var stat protocol.TransferStatResult
	if err := s.Hub.Call(ctx, in.FromMachine, protocol.TypeTransferStat, protocol.TransferStat{
		Path: in.FromPath,
		Mode: mode,
	}, &stat); err != nil {
		return nil, nil, err
	}
	if stat.Size > limits.MaxTransfer {
		return nil, nil, fmt.Errorf("file is %d bytes; v0.1 transfers at most %d", stat.Size, limits.MaxTransfer)
	}
	id := store.NewID("xfer_")
	var offset int64
	for {
		length := limits.TransferChunk
		var chunk protocol.TransferReadResult
		if err := s.Hub.Call(ctx, in.FromMachine, protocol.TypeTransferRead, protocol.TransferRead{
			Path:   in.FromPath,
			Offset: offset,
			Length: length,
		}, &chunk); err != nil {
			return nil, nil, err
		}
		final := chunk.EOF || offset+int64(len(chunk.Data)) >= stat.Size
		if err := s.Hub.Call(ctx, in.ToMachine, protocol.TypeTransferWrite, protocol.TransferWrite{
			TransferID: id,
			Path:       in.ToPath,
			Offset:     offset,
			Data:       chunk.Data,
			Final:      final,
			Size:       stat.Size,
		}, nil); err != nil {
			return nil, nil, err
		}
		offset += int64(len(chunk.Data))
		if final {
			break
		}
		if len(chunk.Data) == 0 {
			return nil, nil, fmt.Errorf("source ended early at %d of %d bytes", offset, stat.Size)
		}
	}
	return textResult(fmt.Sprintf("copied %d bytes from %s:%s to %s:%s via relay", offset, in.FromMachine, in.FromPath, in.ToMachine, in.ToPath))
}
