package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func TestHealthMatchReportsOnOffAndUnreachable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	newDoc := func(url, match string) config.Document {
		return config.Normalize(config.Document{
			Title: "Lab", Theme: "catppuccin-mocha", PollInterval: 60,
			Root: config.Category{
				Name: "Home",
				Items: []config.Item{
					{Type: "link_checked", Name: "Plug", URL: url, HealthURL: url, HealthMatch: match},
				},
			},
		})
	}

	waitStatus := func(t *testing.T, srv *Server, id string) LinkStatus {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			srv.statusMu.RLock()
			st, ok := srv.statuses[id]
			srv.statusMu.RUnlock()
			if ok {
				return st
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected a status for %q", id)
		return LinkStatus{}
	}

	t.Run("on", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"STATUS":10,"POWER":"ON"}`))
		}))
		defer target.Close()

		srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), newDoc(target.URL, `"POWER"\s*:\s*"ON"`), testStaticFS(), target.Client())
		srv.refreshPolling()
		st := waitStatus(t, srv, "plug")
		if !st.Healthy || st.On == nil || !*st.On {
			t.Fatalf("expected healthy+on, got %+v", st)
		}
	})

	t.Run("off", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"STATUS":10,"POWER":"OFF"}`))
		}))
		defer target.Close()

		srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), newDoc(target.URL, `"POWER"\s*:\s*"ON"`), testStaticFS(), target.Client())
		srv.refreshPolling()
		st := waitStatus(t, srv, "plug")
		if !st.Healthy || st.On == nil || *st.On {
			t.Fatalf("expected healthy+off, got %+v", st)
		}
		body, err := json.Marshal(st)
		if err != nil || !strings.Contains(string(body), `"on":false`) {
			t.Fatalf("expected on:false in JSON, got %s (err %v)", body, err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		targetURL := target.URL
		target.Close()

		srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), newDoc(targetURL, `"POWER"`), testStaticFS(), nil)
		srv.refreshPolling()
		st := waitStatus(t, srv, "plug")
		if st.Healthy || st.On != nil {
			t.Fatalf("expected unreachable (healthy=false, on=nil), got %+v", st)
		}
	})
}

func TestCustomCACertificateUploadAndDelete(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer tlsSrv.Close()

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsSrv.Certificate().Raw,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfgPath := filepath.Join(t.TempDir(), "index.yaml")
	srv := newServer(ctx, cfgPath, config.Default(), testStaticFS(), nil)
	handler := srv.routes()

	// Before uploading the CA cert, the self-signed TLS server must fail verification.
	if srv.checkURL(ctx, tlsSrv.URL) {
		t.Fatalf("expected untrusted TLS server to fail before uploading CA")
	}

	// Upload the CA certificate.
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/certs?name=caddy-root.crt", bytes.NewReader(certPEM))
	uploadRec := httptest.NewRecorder()
	handler.ServeHTTP(uploadRec, uploadReq)
	if uploadRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on upload, got %d: %s", uploadRec.Code, uploadRec.Body.String())
	}

	var certs []CertInfo
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &certs); err != nil {
		t.Fatalf("invalid certs JSON: %v", err)
	}
	if len(certs) != 1 || certs[0].Name != "caddy-root.crt" {
		t.Fatalf("unexpected certs after upload: %+v", certs)
	}

	// Now the TLS health check must succeed using the reloaded custom CA pool.
	if !srv.checkURL(ctx, tlsSrv.URL) {
		t.Fatalf("expected TLS server to pass after uploading CA")
	}

	// Deleting the CA must revoke trust again.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/certs/caddy-root.crt", nil)
	delRec := httptest.NewRecorder()
	handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d: %s", delRec.Code, delRec.Body.String())
	}
	if srv.checkURL(ctx, tlsSrv.URL) {
		t.Fatalf("expected TLS server to fail after deleting CA")
	}
}

func TestUploadCertValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := newServer(ctx, filepath.Join(t.TempDir(), "index.yaml"), config.Default(), testStaticFS(), nil)
	handler := srv.routes()

	// Invalid PEM rejected.
	req := httptest.NewRequest(http.MethodPost, "/api/certs?name=bad.crt", strings.NewReader("not a cert"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid PEM, got %d", rec.Code)
	}

	// Private key rejected.
	keyPEM := "-----BEGIN PRIVATE KEY-----\nMIIB\n-----END PRIVATE KEY-----\n"
	req = httptest.NewRequest(http.MethodPost, "/api/certs?name=key.pem", strings.NewReader(keyPEM))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "private key") {
		t.Fatalf("expected 400 rejecting private key, got %d: %s", rec.Code, rec.Body.String())
	}

	// Path sanitization strips directory traversal.
	if got := sanitizeCertName("../../Caddy Root.cer"); got != "Caddy-Root.crt" {
		t.Fatalf("unexpected sanitized name: %q", got)
	}
}
