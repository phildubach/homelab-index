package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"homelab-index/internal/config"
)

func testStaticFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>ok</body></html>")},
	}
}

func TestAPIConfigAlwaysIncludesRootItemsArray(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), config.Default(), testStaticFS(), nil)
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var payload struct {
		Root struct {
			Items []json.RawMessage `json:"items"`
		} `json:"root"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.Root.Items == nil {
		t.Fatalf("expected non-nil root.items array in /api/config response, got: %s", rec.Body.String())
	}
}

func TestUnknownAPIReturnsJSON404(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), config.Default(), testStaticFS(), nil)
	handler := srv.routes()

	req := httptest.NewRequest(http.MethodGet, "/api/nonexistent", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected application/json, got %q", ct)
	}
}

func TestSaveConfigPreservesUnchangedHealthStatus(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doc := config.Normalize(config.Document{
		Title:        "Lab",
		Theme:        "catppuccin-mocha",
		PollInterval: 60,
		Root: config.Category{
			Name: "Home",
			Items: []config.Item{
				{Type: "link_checked", Name: "Service", URL: target.URL},
			},
		},
	})

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), doc, testStaticFS(), target.Client())
	srv.refreshPolling()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.statusMu.RLock()
		st, ok := srv.statuses["service"]
		srv.statusMu.RUnlock()
		if ok && st.Healthy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	hitsAfterFirst := hits.Load()
	if hitsAfterFirst != 1 {
		t.Fatalf("expected 1 initial health check, got %d", hitsAfterFirst)
	}

	// Changing only the theme should preserve the cached status and not re-poll.
	updated := doc
	updated.Theme = "catppuccin-latte"
	body, _ := json.Marshal(updated)
	req := httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on save, got %d: %s", rec.Code, rec.Body.String())
	}

	srv.statusMu.RLock()
	st, ok := srv.statuses["service"]
	srv.statusMu.RUnlock()
	if !ok || !st.Healthy {
		t.Fatalf("expected existing healthy status to be preserved, got ok=%v status=%+v", ok, st)
	}
	if hits.Load() != hitsAfterFirst {
		t.Fatalf("expected no extra poll after theme change, got %d hits", hits.Load())
	}
}

func TestPollDueDoesNotSpawnDuplicateInFlightChecks(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var hits atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		started <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doc := config.Normalize(config.Document{
		Title:        "Lab",
		PollInterval: 60,
		Root: config.Category{
			Name: "Home",
			Items: []config.Item{
				{Type: "link_checked", Name: "Slow", URL: target.URL},
			},
		},
	})

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), doc, testStaticFS(), target.Client())
	now := time.Now()
	srv.pollDue(now)
	<-started

	// Subsequent ticks while the first request is still in-flight must not spawn duplicates.
	srv.pollDue(now.Add(time.Second))
	srv.pollDue(now.Add(2 * time.Second))
	close(release)

	time.Sleep(50 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 in-flight check, got %d", got)
	}
}

func TestCheckURLFallsBackFromHeadToGet(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), config.Default(), testStaticFS(), target.Client())
	if !srv.checkURL(ctx, target.URL) {
		t.Fatalf("expected HEAD 405 -> GET 200 fallback to report healthy")
	}
}
