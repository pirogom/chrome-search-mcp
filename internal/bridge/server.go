package bridge

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var (
	ErrNotConnected = errors.New("chrome extension is not connected")
	ErrServerClosed = errors.New("bridge server is closed")
)

// Config holds configuration for the local WebSocket bridge server.
type Config struct {
	Addr           string
	Token          string
	MaxConcurrency int
	PingInterval   time.Duration
	QueueTimeout   time.Duration
	ExecTimeout    time.Duration
	SearchInterval time.Duration
	Logger         *log.Logger
}

// Client is the interface used by MCP tools to talk to the Chrome Extension.
type Client interface {
	Fetch(ctx context.Context, payload FetchPayload) (*FetchResult, error)
	Search(ctx context.Context, payload SearchPayload) (*SearchResult, error)
	Status() Status
}

// Server hosts a localhost-only WebSocket endpoint for the Chrome Extension.
type Server struct {
	cfg        Config
	logger     *log.Logger
	httpServer *http.Server
	listener   net.Listener
	sem        chan struct{}
	searchSem  chan struct{}

	searchMu     sync.Mutex
	lastSearchAt time.Time

	mu         sync.Mutex
	conn       *websocket.Conn
	writeMu    sync.Mutex
	extVersion string
	pending    map[string]chan Response
	queued     int
	closed     bool
	stopPing   chan struct{}
}

// NewServer creates a new bridge Server.
func NewServer(cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:18765"
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 3
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 20 * time.Second
	}
	if cfg.QueueTimeout <= 0 {
		cfg.QueueTimeout = 120 * time.Second
	}
	if cfg.ExecTimeout <= 0 {
		cfg.ExecTimeout = 30 * time.Second
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	return &Server{
		cfg:       cfg,
		logger:    logger,
		sem:       make(chan struct{}, cfg.MaxConcurrency),
		searchSem: make(chan struct{}, 1),
		pending:   make(map[string]chan Response),
	}
}

// Start binds the TCP listener and starts serving WebSocket connections in the background.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.Addr, err)
	}
	s.listener = ln
	s.cfg.Addr = ln.Addr().String()

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Status())
	})

	s.httpServer = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Printf("bridge http server error: %v", err)
		}
	}()

	s.logger.Printf("bridge listening on ws://%s/ws", s.cfg.Addr)
	return nil
}

// Addr returns the bound address (useful when starting with port 0 in tests).
func (s *Server) Addr() string {
	return s.cfg.Addr
}

// Close shuts down the HTTP/WebSocket server and cancels any pending requests.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.stopPing != nil {
		close(s.stopPing)
		s.stopPing = nil
	}
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.failAllPendingLocked("bridge server closed")
	s.mu.Unlock()

	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}

// Status returns the current connection status.
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{
		Connected:        s.conn != nil,
		ExtensionVersion: s.extVersion,
		WSAddr:           "ws://" + s.cfg.Addr + "/ws",
		PendingRequests:  len(s.pending),
		QueuedRequests:   s.queued,
		MaxConcurrency:   s.cfg.MaxConcurrency,
	}
}

// Fetch sends a fetch request to the Chrome Extension and waits for the result.
func (s *Server) Fetch(ctx context.Context, payload FetchPayload) (*FetchResult, error) {
	execTimeout := s.resolveExecTimeout(payload.TimeoutMs)
	raw, err := s.sendRequest(ctx, TypeFetch, payload, execTimeout, false)
	if err != nil {
		return nil, err
	}
	var res FetchResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode fetch result: %w", err)
	}
	return &res, nil
}

// Search sends a search request to the Chrome Extension and waits for the result.
// Search requests are serialized with a minimum pacing interval to reduce anti-bot triggers.
func (s *Server) Search(ctx context.Context, payload SearchPayload) (*SearchResult, error) {
	execTimeout := s.resolveExecTimeout(payload.TimeoutMs)
	raw, err := s.sendRequest(ctx, TypeSearch, payload, execTimeout, true)
	if err != nil {
		return nil, err
	}
	var res SearchResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode search result: %w", err)
	}
	return &res, nil
}

func (s *Server) resolveExecTimeout(timeoutMs int) time.Duration {
	if timeoutMs > 0 {
		return time.Duration(timeoutMs) * time.Millisecond
	}
	return s.cfg.ExecTimeout
}

func (s *Server) sendRequest(ctx context.Context, msgType MessageType, payload any, execTimeout time.Duration, serializeSearch bool) (json.RawMessage, error) {
	// Phase 1: Wait in queue with dedicated QueueTimeout (separate from execution timeout).
	queueCtx, queueCancel := context.WithTimeout(ctx, s.cfg.QueueTimeout)
	defer queueCancel()

	s.mu.Lock()
	s.queued++
	s.mu.Unlock()

	decrementQueue := func() {
		s.mu.Lock()
		s.queued--
		s.mu.Unlock()
	}

	// If this is a search request, serialize searches first to avoid hammering the search engine.
	if serializeSearch {
		select {
		case s.searchSem <- struct{}{}:
			defer func() {
				s.searchMu.Lock()
				s.lastSearchAt = time.Now()
				s.searchMu.Unlock()
				<-s.searchSem
			}()
		case <-queueCtx.Done():
			decrementQueue()
			return nil, fmt.Errorf("search queue wait timed out or canceled: %w", queueCtx.Err())
		}

		if s.cfg.SearchInterval > 0 {
			s.searchMu.Lock()
			wait := s.cfg.SearchInterval - time.Since(s.lastSearchAt)
			s.searchMu.Unlock()
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-queueCtx.Done():
					timer.Stop()
					decrementQueue()
					return nil, fmt.Errorf("search pacing wait canceled: %w", queueCtx.Err())
				}
			}
		}
	}

	// Acquire general tab concurrency slot.
	select {
	case s.sem <- struct{}{}:
		decrementQueue()
		defer func() { <-s.sem }()
	case <-queueCtx.Done():
		decrementQueue()
		return nil, fmt.Errorf("browser concurrency queue wait timed out or canceled: %w", queueCtx.Err())
	}

	// Phase 2: Execution timeout starts ONLY AFTER acquiring the slot.
	execCtx, execCancel := context.WithTimeout(ctx, execTimeout)
	defer execCancel()

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}

	id := newRequestID()
	respCh := make(chan Response, 1)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrServerClosed
	}
	conn := s.conn
	if conn == nil {
		s.mu.Unlock()
		return nil, ErrNotConnected
	}
	s.pending[id] = respCh
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()

	req := Request{
		ID:      id,
		Type:    msgType,
		Payload: payloadBytes,
	}

	if err := s.writeJSON(conn, req); err != nil {
		return nil, fmt.Errorf("send request to extension: %w", err)
	}

	select {
	case resp := <-respCh:
		if !resp.OK {
			if resp.Error == "" {
				return nil, errors.New("extension returned an unknown error")
			}
			return nil, errors.New(resp.Error)
		}
		return resp.Data, nil
	case <-execCtx.Done():
		return nil, execCtx.Err()
	}
}

func (s *Server) writeJSON(conn *websocket.Conn, v any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteJSON(v)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Token != "" {
		provided := r.URL.Query().Get("token")
		if provided == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				provided = strings.TrimPrefix(auth, "Bearer ")
			}
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true // allow non-browser local clients (e.g., tests)
			}
			return strings.HasPrefix(origin, "chrome-extension://")
		},
		ReadBufferSize:  64 * 1024,
		WriteBufferSize: 64 * 1024,
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logger.Printf("websocket upgrade failed: %v", err)
		return
	}
	// Allow up to 16MB HTML payloads from large web pages.
	conn.SetReadLimit(16 * 1024 * 1024)

	stopPing := make(chan struct{})

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	if s.stopPing != nil {
		close(s.stopPing)
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.conn = conn
	s.stopPing = stopPing
	s.extVersion = r.URL.Query().Get("version")
	s.mu.Unlock()

	s.logger.Printf("chrome extension connected (version=%q)", s.extVersion)

	go s.pingLoop(conn, stopPing)
	s.readLoop(conn, stopPing)
}

func (s *Server) pingLoop(conn *websocket.Conn, stop <-chan struct{}) {
	ticker := time.NewTicker(s.cfg.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			pingReq := Request{
				ID:   "ping-" + newRequestID(),
				Type: TypePing,
			}
			if err := s.writeJSON(conn, pingReq); err != nil {
				s.logger.Printf("bridge ping failed: %v", err)
				_ = conn.Close()
				return
			}
		}
	}
}

func (s *Server) readLoop(conn *websocket.Conn, stopPing chan struct{}) {
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		if s.conn == conn {
			s.conn = nil
			s.extVersion = ""
			if s.stopPing == stopPing {
				close(s.stopPing)
				s.stopPing = nil
			}
			s.failAllPendingLocked("chrome extension disconnected")
		}
		s.mu.Unlock()
		s.logger.Printf("chrome extension disconnected")
	}()

	for {
		var resp Response
		if err := conn.ReadJSON(&resp); err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				s.logger.Printf("bridge read error: %v", err)
			}
			return
		}

		switch resp.Type {
		case TypeHello:
			if resp.Version != "" {
				s.mu.Lock()
				if s.conn == conn {
					s.extVersion = resp.Version
				}
				s.mu.Unlock()
			}
			continue
		case TypePong:
			if resp.Version != "" {
				s.mu.Lock()
				if s.conn == conn {
					s.extVersion = resp.Version
				}
				s.mu.Unlock()
			}
			continue
		}

		if resp.ID == "" {
			continue
		}

		s.mu.Lock()
		ch, ok := s.pending[resp.ID]
		if ok {
			delete(s.pending, resp.ID)
		}
		s.mu.Unlock()

		if ok {
			ch <- resp
		}
	}
}

func (s *Server) failAllPendingLocked(reason string) {
	for id, ch := range s.pending {
		ch <- Response{
			ID:    id,
			OK:    false,
			Error: reason,
		}
		delete(s.pending, id)
	}
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
