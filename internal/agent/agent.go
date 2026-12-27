package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/peer"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

// Agent is one machine's outbound connection to a relay.
type Agent struct {
	Config   Config
	Log      *slog.Logger
	Approver Approver

	exec *Executor

	mu         sync.Mutex
	sess       *peer.Session
	httpClient *http.Client

	systemSampler func(context.Context) *protocol.SystemStats
	sampleMu      sync.Mutex

	ready     chan struct{}
	readyOnce sync.Once
}

// New validates roots and builds the tool executor.
func New(cfg Config, log *slog.Logger) (*Agent, error) {
	if log == nil {
		log = slog.Default()
	}
	if cfg.DashboardTerminal {
		if err := cfg.terminalPolicy(); err != nil {
			return nil, err
		}
	}
	if len(cfg.AllowedRoots) == 0 {
		return nil, errors.New("no allowed roots configured")
	}
	roots := make([]string, 0, len(cfg.AllowedRoots))
	for _, root := range cfg.AllowedRoots {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("allowed root %s: %w", root, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("allowed root %s is not a directory", root)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, err
		}
		roots = append(roots, resolved)
	}
	pol := sandbox.Policy{Roots: roots, Denylist: cfg.Denylist}
	if !cfg.DisableDefaultDenylist {
		pol = pol.WithDefaults()
	}
	dock, err := cfg.docker(roots)
	if err != nil {
		return nil, err
	}
	var browser *Browser
	if len(cfg.BrowserOrigins) > 0 {
		browser, err = NewBrowser(cfg.BrowserOrigins)
		if err != nil {
			return nil, err
		}
	}
	computer := NewComputer(cfg.ComputerUse)
	if cfg.DockerSandbox && cfg.ComputerUse {
		log.Warn("computer_use drives the host desktop outside docker_sandbox")
	}
	jobs := NewJobs()
	jobs.Docker = dock
	if cfg.KeepAwakeEnabled() {
		jobs.awake.w = platformWaker()
		jobs.awake.note = func(msg string) { log.Info(msg) }
	}
	var systemSampler func(context.Context) *protocol.SystemStats
	if cfg.ReportSystem {
		systemSampler = newSystemSampler()
	}
	a := &Agent{
		Config: cfg,
		Log:    log,
		exec: &Executor{
			Policy:          pol,
			RequireApproval: cfg.RequireApproval,
			Jobs:            jobs,
			Sessions:        NewSessions(),
			Awake:           jobs.awake,
			Docker:          dock,
			Browser:         browser,
			Computer:        computer,
		},
		systemSampler: systemSampler,
		ready:         make(chan struct{}),
	}
	a.exec.OnJob = a.emitJob
	a.exec.OnSession = a.emitSession
	client, err := cfg.HTTPClient()
	if err != nil {
		return nil, err
	}
	if cfg.ReadOnly || cfg.DashboardTerminal {
		if client == nil {
			client = &http.Client{}
		}
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	a.httpClient = client
	return a, nil
}

// Ready closes after the first successful hello.
func (a *Agent) Ready() <-chan struct{} { return a.ready }

// Run connects and reconnects until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	defer func() {
		if a.exec.Browser != nil {
			_ = a.exec.Browser.Close()
		}
		a.exec.Sessions.Shutdown(5 * time.Second)
		a.exec.Jobs.Shutdown(10 * time.Second)
	}()
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := time.Now()
		err := a.session(ctx)
		a.writeStatus(false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		a.Log.Warn("connection ended", "error", err)
		if err != nil && strings.Contains(err.Error(), "already connected") {
			a.Log.Error("another agent is already connected as this machine; leaving it in place and retrying later")
			backoff = 30 * time.Second
		} else if time.Since(start) > 10*time.Second {
			backoff = time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (a *Agent) session(ctx context.Context) error {
	wsURL, err := WSURL(a.Config.RelayURL)
	if err != nil {
		return err
	}
	a.exec.Approver = a.Approver
	a.exec.RequireApproval = a.Config.RequireApproval
	header := http.Header{"Authorization": []string{"Bearer " + a.Config.Credential}}
	var terminal terminalConnection
	defer terminal.close()
	sess, err := peer.DialClient(ctx, wsURL, header, func(ctx context.Context, msg protocol.Message) protocol.Message {
		return a.dispatch(ctx, &terminal, msg)
	}, a.httpClient)
	if err != nil {
		return err
	}
	defer a.exec.AbortTransfers()
	defer sess.Close()
	a.mu.Lock()
	a.sess = sess
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.sess == sess {
			a.sess = nil
		}
		a.mu.Unlock()
	}()

	// Serve owns the read/write loops. Hello has to go out after those
	// loops are running, or the request sits in the send buffer forever.
	// sessCtx outlives a shutdown signal so job-status notifications can
	// still be written before the socket closes.
	sessCtx, sessCancel := context.WithCancel(context.Background())
	defer sessCancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- sess.Serve(sessCtx) }()
	go func() {
		select {
		case <-ctx.Done():
			terminal.close()
			if a.exec.Browser != nil {
				_ = a.exec.Browser.Close()
			}
			a.exec.Sessions.Shutdown(5 * time.Second)
			a.exec.Jobs.Shutdown(10 * time.Second)
			sessCancel()
		case <-sess.Done():
		}
	}()

	host, _ := os.Hostname()
	resp, err := sess.Request(ctx, protocol.TypeHello, protocol.Hello{
		Name:              a.Config.Name,
		Version:           version.Version,
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		Hostname:          host,
		ReadOnly:          a.Config.ReadOnly,
		DashboardTerminal: a.Config.DashboardTerminal,
	})
	if err != nil {
		sess.Close()
		<-serveErr
		return err
	}
	var welcome protocol.Welcome
	if err := protocol.Decode(resp.Payload, &welcome); err != nil {
		return err
	}
	if !welcome.OK {
		if welcome.Error != "" {
			return fmt.Errorf("relay rejected hello: %s", welcome.Error)
		}
		return errors.New("relay rejected hello")
	}
	terminal.allowed.Store(a.Config.DashboardTerminal && welcome.DashboardTerminal)
	if a.Config.DashboardTerminal && !welcome.DashboardTerminal {
		a.Log.Warn("dashboard terminal remains off. Check the relay version, direct HTTPS connection and private --allow list.")
	}
	a.Log.Info("agent connected", "name", a.Config.Name)
	a.readyOnce.Do(func() { close(a.ready) })
	a.writeStatus(true)
	for _, ev := range a.exec.Jobs.Snapshot() {
		if ev.Status == "running" {
			continue
		}
		a.sendJob(ctx, ev)
	}
	for _, ev := range a.exec.Sessions.Snapshot() {
		if ev.Status == "running" {
			continue
		}
		a.sendSession(ctx, ev)
	}
	go a.heartbeat(sessCtx, sess)
	return <-serveErr
}

func (a *Agent) heartbeat(ctx context.Context, sess *peer.Session) {
	t := time.NewTimer(0)
	defer t.Stop()
	sampled := make(chan *protocol.SystemStats, 1)
	sampling := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-sess.Done():
			return
		case <-t.C:
			a.exec.reapStaleTransfers()
			a.notifyHeartbeat(ctx, sess, nil)
			if a.systemSampler != nil && !sampling {
				sampling = true
				sampleCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				sampler := a.systemSampler
				go func() {
					defer cancel()
					a.sampleMu.Lock()
					stats := sampler(sampleCtx)
					a.sampleMu.Unlock()
					sampled <- boundedSystemStats(stats)
				}()
			}
			t.Reset(limits.HeartbeatInterval)
		case stats := <-sampled:
			sampling = false
			if stats != nil {
				a.notifyHeartbeat(ctx, sess, stats)
			}
		}
	}
}

func (a *Agent) notifyHeartbeat(ctx context.Context, sess *peer.Session, stats *protocol.SystemStats) {
	nctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = sess.Notify(nctx, protocol.TypeHeartbeat, protocol.Heartbeat{
		Unix:   time.Now().Unix(),
		System: stats,
	})
}

func boundedSystemStats(stats *protocol.SystemStats) *protocol.SystemStats {
	if stats == nil {
		return nil
	}
	out := *stats
	out.CPUModel = limits.Truncate(strings.ToValidUTF8(stats.CPUModel, ""), 256)
	out.OSVersion = limits.Truncate(strings.ToValidUTF8(stats.OSVersion, ""), 256)
	out.Disks = append([]protocol.DiskStats(nil), stats.Disks...)
	if len(out.Disks) > 32 {
		out.Disks = out.Disks[:32]
	}
	return &out
}

func (a *Agent) emitSession(ev protocol.SessionEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.sendSession(ctx, ev)
}

func (a *Agent) sendSession(ctx context.Context, ev protocol.SessionEvent) {
	a.mu.Lock()
	sess := a.sess
	a.mu.Unlock()
	if sess == nil {
		return
	}
	_, _ = sess.Request(ctx, protocol.TypeSessionEvent, ev)
}

func (a *Agent) emitJob(ev protocol.JobEvent) {
	// Background, not the caller's context: a SIGTERM has already cancelled
	// that context, and this send is what records the final status.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.sendJob(ctx, ev)
}

// sendJob waits until the relay has applied the status. A notification would
// only sit in the write buffer, and cancelling the read context closes the
// TCP connection immediately, so the relay can miss the last event.
func (a *Agent) sendJob(ctx context.Context, ev protocol.JobEvent) {
	a.mu.Lock()
	sess := a.sess
	a.mu.Unlock()
	if sess == nil {
		return
	}
	_, _ = sess.Request(ctx, protocol.TypeJobEvent, ev)
}

func (a *Agent) handle(ctx context.Context, msg protocol.Message) protocol.Message {
	// The relay also limits access. Enforce the local owner's choice here
	// before dispatching any RPC, including future jobs or transfer types.
	if a.Config.ReadOnly && msg.Type != protocol.TypeToolCall {
		return result(msg.Type+"_result", protocol.Ack{Error: "this device is read-only"})
	}
	switch msg.Type {
	case protocol.TypeToolCall:
		var call protocol.ToolCall
		if err := protocol.Decode(msg.Payload, &call); err != nil {
			return result(protocol.TypeToolResult, protocol.ToolResult{Error: err.Error()})
		}
		if a.Config.ReadOnly {
			switch call.Name {
			case "list_dir", "read_file", "search_files":
			default:
				return result(protocol.TypeToolResult, protocol.ToolResult{Error: "this device is read-only"})
			}
		}
		res, err := a.exec.ExecResult(ctx, call.Name, call.Arguments)
		if err != nil {
			return result(protocol.TypeToolResult, protocol.ToolResult{Error: err.Error()})
		}
		res.OK = true
		return result(protocol.TypeToolResult, res)
	case protocol.TypeSessionStart:
		var spec protocol.SessionStart
		if err := protocol.Decode(msg.Payload, &spec); err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := CheckCommand(spec.Command); err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		cwd, err := a.exec.cwd(spec.Cwd)
		if err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		env, err := mergeEnv(spec.Env)
		if err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.gate(ctx, "start_session", spec.Command); err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.Sessions.Start(spec, cwd, env, a.exec.OnSession); err != nil {
			return result(protocol.TypeSessionStartResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeSessionStartResult, protocol.Ack{OK: true})
	case protocol.TypeSessionWrite:
		var wr protocol.SessionWrite
		if err := protocol.Decode(msg.Payload, &wr); err != nil {
			return result(protocol.TypeSessionWriteResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.gate(ctx, "session_write", wr.ID); err != nil {
			return result(protocol.TypeSessionWriteResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.Sessions.Write(wr.ID, wr.Data); err != nil {
			return result(protocol.TypeSessionWriteResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeSessionWriteResult, protocol.Ack{OK: true})
	case protocol.TypeSessionRead:
		var q protocol.SessionRead
		_ = protocol.Decode(msg.Payload, &q)
		out, err := a.exec.Sessions.Read(q.ID, q.Offset, q.Limit)
		if err != nil {
			out.OK = false
			out.Error = err.Error()
		}
		return result(protocol.TypeSessionReadResult, out)
	case protocol.TypeSessionList:
		return result(protocol.TypeSessionListResult, protocol.SessionList{OK: true, Sessions: a.exec.Sessions.List()})
	case protocol.TypeSessionKill:
		var ref protocol.JobRef
		_ = protocol.Decode(msg.Payload, &ref)
		if err := a.exec.gate(ctx, "kill_session", ref.ID); err != nil {
			return result(protocol.TypeSessionKillResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.Sessions.Kill(ref.ID); err != nil {
			return result(protocol.TypeSessionKillResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeSessionKillResult, protocol.Ack{OK: true})
	case protocol.TypeJobStart:
		var spec protocol.JobStart
		if err := protocol.Decode(msg.Payload, &spec); err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := CheckCommand(spec.Command); err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		cwd, err := a.exec.cwd(spec.Cwd)
		if err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		env, err := a.exec.commandEnv(spec.Env)
		if err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.gate(ctx, "start_job", spec.Command); err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.Jobs.Start(spec, cwd, env, a.exec.OnJob); err != nil {
			return result(protocol.TypeJobStartResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeJobStartResult, protocol.Ack{OK: true})
	case protocol.TypeJobStatus:
		var ref protocol.JobRef
		_ = protocol.Decode(msg.Payload, &ref)
		view, err := a.exec.Jobs.Status(ref.ID)
		if err != nil {
			view.OK = false
			view.Error = err.Error()
		}
		return result(protocol.TypeJobStatusResult, view)
	case protocol.TypeJobLogs:
		var q protocol.JobLogsQuery
		_ = protocol.Decode(msg.Payload, &q)
		logs, err := a.exec.Jobs.Logs(q.ID, q.Offset, q.Limit)
		if err != nil {
			logs.OK = false
			logs.Error = err.Error()
		}
		return result(protocol.TypeJobLogsResult, logs)
	case protocol.TypeJobCancel:
		var ref protocol.JobRef
		_ = protocol.Decode(msg.Payload, &ref)
		if err := a.exec.gate(ctx, "cancel_job", ref.ID); err != nil {
			return result(protocol.TypeJobCancelResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.Jobs.Cancel(ref.ID); err != nil {
			return result(protocol.TypeJobCancelResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeJobCancelResult, protocol.Ack{OK: true})
	case protocol.TypeTransferStat:
		var q protocol.TransferStat
		_ = protocol.Decode(msg.Payload, &q)
		stat, err := a.exec.StatTransfer(q.Path, q.Mode)
		if err != nil && stat.Error == "" {
			stat.Error = err.Error()
		}
		return result(protocol.TypeTransferStatResult, stat)
	case protocol.TypeTransferRead:
		var q protocol.TransferRead
		_ = protocol.Decode(msg.Payload, &q)
		chunk, err := a.exec.ReadTransfer(q.Path, q.Offset, q.Length)
		if err != nil && chunk.Error == "" {
			chunk.Error = err.Error()
		}
		return result(protocol.TypeTransferReadResult, chunk)
	case protocol.TypeTransferWrite:
		var q protocol.TransferWrite
		if err := protocol.Decode(msg.Payload, &q); err != nil {
			return result(protocol.TypeTransferWriteResult, protocol.Ack{Error: err.Error()})
		}
		if err := a.exec.WriteTransfer(ctx, q); err != nil {
			return result(protocol.TypeTransferWriteResult, protocol.Ack{Error: err.Error()})
		}
		return result(protocol.TypeTransferWriteResult, protocol.Ack{OK: true})
	default:
		return result(msg.Type+"_result", protocol.Ack{Error: "unknown request"})
	}
}

func result(typ string, payload any) protocol.Message {
	return protocol.Message{Type: typ, Payload: protocol.Encode(payload)}
}

// WSURL turns a relay base URL into the agent websocket URL.
func WSURL(relay string) (string, error) {
	u, err := url.Parse(relay)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("relay URL must be http or https")
	}
	if u.Host == "" {
		return "", fmt.Errorf("relay URL is missing a host")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/agent/ws"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}
