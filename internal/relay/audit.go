package relay

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/redact"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func (s *Server) auditMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		if method == "tools/call" {
			s.recordAudit(ctx, req, result, err)
		}
		return result, err
	}
}

func (s *Server) recordAudit(ctx context.Context, req mcp.Request, result mcp.Result, callErr error) {
	if req == nil || !mcp.HasParams(req) {
		return
	}
	params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
	if !ok || params == nil || params.Name == "" {
		return
	}
	tokenName := tokenNameOf(ctx, req)
	toolName := s.tools.canonical(params.Name)
	machine := machineFromArgs(params.Arguments)
	if machine == "" {
		machine = s.machineForJob(toolName, params.Arguments)
	}
	okCall := callErr == nil
	errText := ""
	if callErr != nil {
		errText = callErr.Error()
	}
	if res, is := result.(*mcp.CallToolResult); is && res != nil && res.IsError {
		okCall = false
		if errText == "" {
			errText = firstText(res)
		}
	}
	ev := store.AuditEvent{
		CreatedAt: time.Now().UTC(),
		TokenName: tokenName,
		Machine:   machine,
		Tool:      toolName,
		Args:      redact.Args(params.Arguments),
		OK:        okCall,
		Error:     clipErr(redact.Text(errText)),
	}
	if err := s.Store.AddAudit(ev); err != nil {
		s.Log.Error("audit write failed", "tool", toolName, "err", err.Error())
	}
}

func tokenNameOf(ctx context.Context, req mcp.Request) string {
	if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
		if name, ok := extra.TokenInfo.Extra["name"].(string); ok {
			return name
		}
	}
	if info := auth.TokenInfoFromContext(ctx); info != nil && info.Extra != nil {
		if name, ok := info.Extra["name"].(string); ok {
			return name
		}
	}
	return ""
}

func machineFromArgs(raw json.RawMessage) string {
	var m struct {
		Machine string `json:"machine"`
		From    string `json:"from_machine"`
		To      string `json:"to_machine"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if m.Machine != "" {
		return m.Machine
	}
	if m.From != "" && m.To != "" {
		return m.From + "->" + m.To
	}
	if m.From != "" {
		return m.From
	}
	return m.To
}

func (s *Server) machineForJob(tool string, raw json.RawMessage) string {
	switch tool {
	case "job_status", "job_logs", "cancel_job":
		var m struct {
			ID string `json:"job_id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil || m.ID == "" {
			return ""
		}
		job, err := s.Store.GetJob(m.ID)
		if err != nil {
			return ""
		}
		return job.Machine
	case "session_write", "session_read", "kill_session":
		var m struct {
			ID string `json:"session_id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil || m.ID == "" {
			return ""
		}
		sess, err := s.Store.GetSession(m.ID)
		if err != nil {
			return ""
		}
		return sess.Machine
	default:
		return ""
	}
}

func firstText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

func clipErr(s string) string {
	const n = 400
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for count := 0; count < n && i < len(s); count++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}
