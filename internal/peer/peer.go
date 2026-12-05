// Package peer is a small request/response session over a WebSocket.
// Frames are held only in memory while a call is in flight.
package peer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

// Handler answers a request frame. The returned message's ID and Reply flag
// are set by the session.
type Handler func(ctx context.Context, msg protocol.Message) protocol.Message

// Session is one agent connection.
type Session struct {
	ws      *websocket.Conn
	handler Handler
	OnNote  func(protocol.Message)
	Log     *slog.Logger

	send    chan protocol.Message
	done    chan struct{}
	once    sync.Once
	started atomic.Bool

	mu      sync.Mutex
	pending map[string]chan protocol.Message
	last    time.Time
}

// Accept upgrades an HTTP request.
func Accept(w http.ResponseWriter, r *http.Request, h Handler) (*Session, error) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	return newSession(c, h), nil
}

// Dial opens a client connection. url may be http(s); the library upgrades it.
func Dial(ctx context.Context, url string, header http.Header, h Handler) (*Session, error) {
	return DialClient(ctx, url, header, h, nil)
}

// DialClient is Dial with an HTTP client. A nil client uses the default.
// The client is how an agent presents a TLS certificate.
func DialClient(ctx context.Context, url string, header http.Header, h Handler, client *http.Client) (*Session, error) {
	return dial(ctx, url, header, h, client)
}

func dial(ctx context.Context, url string, header http.Header, h Handler, client *http.Client) (*Session, error) {
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader:      header,
		HTTPClient:      client,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	return newSession(c, h), nil
}

func newSession(c *websocket.Conn, h Handler) *Session {
	c.SetReadLimit(4 << 20)
	return &Session{
		ws:      c,
		handler: h,
		send:    make(chan protocol.Message, 32),
		done:    make(chan struct{}),
		pending: make(map[string]chan protocol.Message),
		last:    time.Now(),
		Log:     slog.Default(),
	}
}

// Done closes when the session is finished.
func (s *Session) Done() <-chan struct{} { return s.done }

// Close asks the session to finish. The write loop drains frames already
// queued (including a final job status) and then closes the socket. It is
// safe to call more than once. If Serve was never started, the socket is
// closed here.
func (s *Session) Close() {
	s.once.Do(func() {
		close(s.done)
		if !s.started.Load() {
			_ = s.ws.Close(websocket.StatusNormalClosure, "")
		}
	})
}

// Request sends a frame and waits for the matching reply.
func (s *Session) Request(ctx context.Context, typ string, payload any) (protocol.Message, error) {
	id, err := randID()
	if err != nil {
		return protocol.Message{}, err
	}
	ch := make(chan protocol.Message, 1)
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	msg := protocol.Message{ID: id, Type: typ, Payload: protocol.Encode(payload)}
	if err := s.enqueue(ctx, msg); err != nil {
		return protocol.Message{}, err
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-ctx.Done():
		return protocol.Message{}, ctx.Err()
	case <-s.done:
		return protocol.Message{}, errors.New("connection closed")
	}
}

// Notify sends a frame that does not expect a reply.
func (s *Session) Notify(ctx context.Context, typ string, payload any) error {
	return s.enqueue(ctx, protocol.Message{Type: typ, Payload: protocol.Encode(payload)})
}

func (s *Session) enqueue(ctx context.Context, msg protocol.Message) error {
	select {
	case s.send <- msg:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("connection closed")
	}
}

// Serve reads frames until the connection ends.
func (s *Session) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.Close()
	s.started.Store(true)
	go s.writeLoop()
	go s.watch()
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.done:
		}
	}()
	for {
		_, data, err := s.ws.Read(ctx)
		if err != nil {
			return err
		}
		s.touch()
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			s.Log.Warn("discarding malformed frame")
			continue
		}
		if msg.Reply {
			s.deliver(msg)
			continue
		}
		if msg.ID != "" && s.handler != nil {
			go s.dispatch(ctx, msg)
			continue
		}
		if s.OnNote != nil {
			s.OnNote(msg)
		}
	}
}

func (s *Session) touch() {
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

func (s *Session) deliver(msg protocol.Message) {
	s.mu.Lock()
	ch := s.pending[msg.ID]
	s.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- msg:
	default:
	}
}

func (s *Session) dispatch(ctx context.Context, msg protocol.Message) {
	defer func() {
		if rec := recover(); rec != nil {
			s.Log.Error("handler panic", "type", msg.Type)
			s.reply(ctx, msg, protocol.Message{
				Type:    msg.Type + "_result",
				Payload: protocol.Encode(protocol.Ack{OK: false, Error: "internal error"}),
			})
		}
	}()
	resp := s.handler(ctx, msg)
	if resp.Type == "" {
		resp.Type = msg.Type + "_result"
	}
	s.reply(ctx, msg, resp)
}

func (s *Session) reply(ctx context.Context, req, resp protocol.Message) {
	resp.ID = req.ID
	resp.Reply = true
	_ = s.enqueue(ctx, resp)
}

func (s *Session) writeLoop() {
	defer func() { _ = s.ws.Close(websocket.StatusNormalClosure, "") }()
	for {
		select {
		case <-s.done:
			s.drainSends()
			return
		case msg := <-s.send:
			if err := s.writeMsg(msg); err != nil {
				s.Close()
				return
			}
		}
	}
}

// drainSends writes frames that were queued before Close. Notify only waits
// for the buffer, so a shutdown status can still be sitting here when the
// session is asked to finish.
func (s *Session) drainSends() {
	for {
		select {
		case msg := <-s.send:
			if err := s.writeMsg(msg); err != nil {
				return
			}
		default:
			return
		}
	}
}

func (s *Session) writeMsg(msg protocol.Message) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return nil
	}
	wctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.ws.Write(wctx, websocket.MessageText, b)
}

func (s *Session) watch() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.mu.Lock()
			last := s.last
			s.mu.Unlock()
			if time.Since(last) > limits.HeartbeatTimeout {
				s.Log.Warn("heartbeat timeout")
				s.Close()
				return
			}
		}
	}
}

func randID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
