package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestBridgeServer_FetchAndAuth(t *testing.T) {
	srv := NewServer(Config{
		Addr:           "127.0.0.1:0",
		Token:          "secret-token",
		MaxConcurrency: 2,
		PingInterval:   50 * time.Millisecond,
		Logger:         log.New(io.Discard, "", 0),
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	// 1. Fetch before extension connects should return ErrNotConnected.
	_, err := srv.Fetch(context.Background(), FetchPayload{URL: "https://example.com"})
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected ErrNotConnected, got %v", err)
	}

	// 2. Unauthorized WebSocket client should be rejected.
	wsURL := "ws://" + srv.Addr() + "/ws"
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthorized, got err=%v resp=%v", err, resp)
	}

	// 3. Authorized mock extension connects.
	conn, _, err := websocket.DefaultDialer.Dial(wsURL+"?token=secret-token&version=0.1.0", nil)
	if err != nil {
		t.Fatalf("dial with token failed: %v", err)
	}
	defer conn.Close()

	// Run mock extension responder loop.
	go func() {
		for {
			var req Request
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			switch req.Type {
			case TypePing:
				_ = conn.WriteJSON(Response{ID: req.ID, Type: TypePong, OK: true, Version: "0.1.0"})
			case TypeFetch:
				data, _ := json.Marshal(FetchResult{
					Title:       "Example Domain",
					FinalURL:    "https://example.com/",
					HTML:        "<html><body><h1>Example</h1><p>Hello</p></body></html>",
					TextContent: "Example Hello",
				})
				_ = conn.WriteJSON(Response{ID: req.ID, OK: true, Data: data})
			}
		}
	}()

	// Wait briefly for server to register connection.
	deadline := time.Now().Add(2 * time.Second)
	for !srv.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !srv.Status().Connected {
		t.Fatal("expected extension to be connected")
	}

	// 4. Perform Fetch through bridge.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := srv.Fetch(ctx, FetchPayload{URL: "https://example.com", WaitMs: 100, TimeoutMs: 2000})
	if err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}
	if res.Title != "Example Domain" || res.FinalURL != "https://example.com/" {
		t.Fatalf("unexpected FetchResult: %+v", res)
	}
}

func TestBridgeServer_QueueTimeoutSeparationAndSearchPacing(t *testing.T) {
	srv := NewServer(Config{
		Addr:           "127.0.0.1:0",
		MaxConcurrency: 1,
		ExecTimeout:    250 * time.Millisecond,
		QueueTimeout:   3 * time.Second,
		SearchInterval: 80 * time.Millisecond,
		PingInterval:   5 * time.Second,
		Logger:         log.New(io.Discard, "", 0),
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	conn, _, err := websocket.DefaultDialer.Dial("ws://"+srv.Addr()+"/ws?version=0.1.0", nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	var writeMu sync.Mutex
	var activeSearches int32
	var maxActiveSearches int32

	go func() {
		for {
			var req Request
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			go func(r Request) {
				switch r.Type {
				case TypeFetch:
					time.Sleep(110 * time.Millisecond)
					data, _ := json.Marshal(FetchResult{Title: "OK", FinalURL: "https://example.com"})
					writeMu.Lock()
					_ = conn.WriteJSON(Response{ID: r.ID, OK: true, Data: data})
					writeMu.Unlock()
				case TypeSearch:
					cur := atomic.AddInt32(&activeSearches, 1)
					for {
						prev := atomic.LoadInt32(&maxActiveSearches)
						if cur <= prev || atomic.CompareAndSwapInt32(&maxActiveSearches, prev, cur) {
							break
						}
					}
					time.Sleep(20 * time.Millisecond)
					atomic.AddInt32(&activeSearches, -1)
					data, _ := json.Marshal(SearchResult{Engine: "duckduckgo"})
					writeMu.Lock()
					_ = conn.WriteJSON(Response{ID: r.ID, OK: true, Data: data})
					writeMu.Unlock()
				}
			}(req)
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !srv.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Fire 3 concurrent Fetch requests with MaxConcurrency=1, each taking 110ms (~330ms total > 250ms ExecTimeout).
	// All 3 must succeed because ExecTimeout only starts after acquiring the queue slot.
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := srv.Fetch(context.Background(), FetchPayload{URL: "https://example.com", TimeoutMs: 250})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("expected queued fetch to succeed without premature timeout, got: %v", err)
	}

	// 2. Fire 3 concurrent Search requests; verify serialization (max active == 1) and pacing interval.
	start := time.Now()
	serrs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := srv.Search(context.Background(), SearchPayload{Query: "go", Engine: "duckduckgo", SearchURL: "https://html.duckduckgo.com/html/?q=go"})
			if err != nil {
				serrs <- err
			}
		}()
	}
	wg.Wait()
	close(serrs)
	for err := range serrs {
		t.Fatalf("search failed: %v", err)
	}
	if max := atomic.LoadInt32(&maxActiveSearches); max != 1 {
		t.Fatalf("expected serialized searches (max active 1), got %d", max)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("expected search pacing >= 150ms for 3 searches, got %v", elapsed)
	}
}
