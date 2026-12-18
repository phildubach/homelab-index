package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"homelab-index/internal/config"
)

//go:embed all:web/dist
var embeddedFiles embed.FS

type LinkStatus struct {
	Healthy bool      `json:"healthy"`
	Checked time.Time `json:"checked"`
	On      *bool     `json:"on,omitempty"`
}

type Server struct {
	configPath   string
	customClient bool
	clientMu     sync.RWMutex
	httpClient   *http.Client
	staticFS     fs.FS
	pollCtx      context.Context

	mu  sync.RWMutex
	doc config.Document

	statusMu   sync.RWMutex
	statuses   map[string]LinkStatus
	nextPoll   map[string]time.Time
	lastTarget map[string]string
	lastMatch  map[string]string
	inFlight   map[string]uint64
	pollSeq    uint64
}

func newServer(ctx context.Context, configPath string, doc config.Document, staticFS fs.FS, client *http.Client) *Server {
	s := &Server{
		configPath:   configPath,
		customClient: client != nil,
		httpClient:   client,
		staticFS:     staticFS,
		pollCtx:      ctx,
		doc:          doc,
		statuses:     map[string]LinkStatus{},
		nextPoll:     map[string]time.Time{},
		lastTarget:   map[string]string{},
		lastMatch:    map[string]string{},
		inFlight:     map[string]uint64{},
	}
	if s.httpClient == nil {
		s.httpClient = buildHTTPClient(s.caDir())
	}
	return s
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func effectiveHealthURL(item config.Item) string {
	if healthURL := strings.TrimSpace(item.HealthURL); healthURL != "" {
		return healthURL
	}
	return strings.TrimSpace(item.URL)
}

func checkedItems(items []config.Item, out *[]config.Item) {
	for _, item := range items {
		if item.Type == "link_checked" {
			*out = append(*out, item)
		}
		if item.Type == "category" {
			checkedItems(item.Items, out)
		}
	}
}

func (s *Server) apiConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	current := s.doc
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, current)
}

func (s *Server) saveConfig(w http.ResponseWriter, r *http.Request) {
	var next config.Document
	reader := http.MaxBytesReader(w, r.Body, 5<<20)
	if err := json.NewDecoder(reader).Decode(&next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + err.Error()})
		return
	}
	next = config.Normalize(next)
	if err := config.Validate(next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	if err := config.Save(s.configPath, next); err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.doc = next
	s.mu.Unlock()
	s.refreshPolling()
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) importHandler(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read import"})
		return
	}
	next, err := config.Parse(data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	if err := config.Save(s.configPath, next); err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.doc = next
	s.mu.Unlock()
	s.refreshPolling()
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) reloadConfig(w http.ResponseWriter, r *http.Request) {
	next, err := config.Load(s.configPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	s.doc = next
	s.mu.Unlock()
	s.reloadHTTPClient()
	s.refreshPolling()
	s.repollAll()
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) statusConfig(w http.ResponseWriter, r *http.Request) {
	s.statusMu.RLock()
	snapshot := make(map[string]LinkStatus, len(s.statuses))
	for id, status := range s.statuses {
		snapshot[id] = status
	}
	s.statusMu.RUnlock()
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) exportConfig(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(s.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			s.mu.RLock()
			current := s.doc
			s.mu.RUnlock()
			marshaled, marshalErr := config.Marshal(current)
			if marshalErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": marshalErr.Error()})
				return
			}
			data = marshaled
		} else {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-yaml")
	w.Header().Set("Content-Disposition", "attachment; filename=index.yaml")
	_, _ = w.Write(data)
}

type pollTask struct {
	item            config.Item
	target          string
	match           *regexp.Regexp
	defaultInterval int
	seq             uint64
}

// compileHealthMatch returns nil for an empty pattern; config validation
// rejects malformed patterns at save/load, so a compile error is unreachable.
func compileHealthMatch(pattern string) *regexp.Regexp {
	if strings.TrimSpace(pattern) == "" {
		return nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	return re
}

// fetchBody GETs target and returns up to 4KB of the response body.
func (s *Server) fetchBody(ctx context.Context, target string) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", false
	}
	resp, err := s.getHTTPClient().Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return "", false
	}
	return string(body), true
}

func (s *Server) checkURL(ctx context.Context, target string) bool {
	client := s.getHTTPClient()
	doRequest := func(method string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}

	status, err := doRequest(http.MethodHead)
	if err != nil {
		return false
	}
	if status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		status, err = doRequest(http.MethodGet)
		if err != nil {
			return false
		}
	}
	return status >= 200 && status < 400
}

func (s *Server) runPollTask(task pollTask) {
	var status LinkStatus
	if task.match != nil {
		if body, ok := s.fetchBody(s.pollCtx, task.target); ok {
			on := task.match.MatchString(body)
			status = LinkStatus{Healthy: true, On: &on}
		} else {
			status = LinkStatus{Healthy: false}
		}
	} else {
		status = LinkStatus{Healthy: s.checkURL(s.pollCtx, task.target)}
	}
	now := time.Now()
	interval := task.item.PollInterval
	if interval <= 0 {
		interval = task.defaultInterval
	}
	if interval <= 0 {
		interval = config.DefaultPollInterval
	}

	s.statusMu.Lock()
	if s.inFlight[task.item.ID] == task.seq {
		delete(s.inFlight, task.item.ID)
	}
	if s.pollCtx.Err() == nil && s.lastTarget[task.item.ID] == task.target {
		status.Checked = now
		s.statuses[task.item.ID] = status
		s.nextPoll[task.item.ID] = now.Add(time.Duration(interval) * time.Second)
	}
	s.statusMu.Unlock()
}

func (s *Server) refreshPolling() {
	s.mu.RLock()
	current := s.doc
	s.mu.RUnlock()

	var items []config.Item
	checkedItems(current.Root.Items, &items)

	active := make(map[string]struct{}, len(items))
	for _, item := range items {
		active[item.ID] = struct{}{}
	}

	var tasks []pollTask
	s.statusMu.Lock()
	for id := range s.lastTarget {
		if _, ok := active[id]; !ok {
			delete(s.lastTarget, id)
			delete(s.lastMatch, id)
			delete(s.statuses, id)
			delete(s.nextPoll, id)
			delete(s.inFlight, id)
		}
	}
	for _, item := range items {
		target := effectiveHealthURL(item)
		matchPattern := item.HealthMatch
		prevTarget, hadTarget := s.lastTarget[item.ID]
		prevMatch := s.lastMatch[item.ID]
		if !hadTarget || prevTarget != target || prevMatch != matchPattern {
			s.lastTarget[item.ID] = target
			s.lastMatch[item.ID] = matchPattern
			delete(s.statuses, item.ID)
			delete(s.nextPoll, item.ID)
			s.pollSeq++
			seq := s.pollSeq
			s.inFlight[item.ID] = seq
			tasks = append(tasks, pollTask{
				item:            item,
				target:          target,
				match:           compileHealthMatch(matchPattern),
				defaultInterval: current.PollInterval,
				seq:             seq,
			})
		}
	}
	s.statusMu.Unlock()

	for _, task := range tasks {
		go s.runPollTask(task)
	}
}

func (s *Server) pollDue(now time.Time) {
	s.mu.RLock()
	current := s.doc
	s.mu.RUnlock()

	var items []config.Item
	checkedItems(current.Root.Items, &items)

	var tasks []pollTask
	s.statusMu.Lock()
	for _, item := range items {
		if s.inFlight[item.ID] != 0 {
			continue
		}
		dueTime, exists := s.nextPoll[item.ID]
		if !exists || !dueTime.After(now) {
			target := effectiveHealthURL(item)
			s.lastTarget[item.ID] = target
			s.pollSeq++
			seq := s.pollSeq
			s.inFlight[item.ID] = seq
			tasks = append(tasks, pollTask{
				item:            item,
				target:          target,
				match:           compileHealthMatch(item.HealthMatch),
				defaultInterval: current.PollInterval,
				seq:             seq,
			})
		}
	}
	s.statusMu.Unlock()

	for _, task := range tasks {
		go s.runPollTask(task)
	}
}

func (s *Server) pollLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.pollDue(now)
		}
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", s.apiConfig)
	mux.HandleFunc("PUT /api/config", s.saveConfig)
	mux.HandleFunc("POST /api/import", s.importHandler)
	mux.HandleFunc("POST /api/reload", s.reloadConfig)
	mux.HandleFunc("GET /api/export", s.exportConfig)
	mux.HandleFunc("GET /api/status", s.statusConfig)
	mux.HandleFunc("GET /api/certs", s.listCerts)
	mux.HandleFunc("POST /api/certs", s.uploadCert)
	mux.HandleFunc("DELETE /api/certs/{name}", s.deleteCert)

	fileServer := http.FileServer(http.FS(s.staticFS))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/api" || strings.HasPrefix(path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		if path != "/" {
			trimmed := strings.TrimPrefix(path, "/")
			if f, err := s.staticFS.Open(trimmed); err == nil {
				info, statErr := f.Stat()
				_ = f.Close()
				if statErr == nil && !info.IsDir() {
					fileServer.ServeHTTP(w, r)
					return
				}
			}
		}
		requestIndex, err := s.staticFS.Open("index.html")
		if err != nil {
			http.Error(w, "frontend not built", http.StatusNotFound)
			return
		}
		defer requestIndex.Close()
		info, _ := requestIndex.Stat()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", info.ModTime(), requestIndex.(io.ReadSeeker))
	}))
	return mux
}

func main() {
	configPath := envOr("CONFIG_PATH", "/config/index.yaml")
	loaded, err := config.Load(configPath)
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if err := config.Save(configPath, loaded); err != nil {
			log.Fatalf("could not create config: %v", err)
		}
	}

	staticFS, err := fs.Sub(embeddedFiles, "web/dist")
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := newServer(ctx, configPath, loaded, staticFS, nil)
	srv.refreshPolling()
	go srv.pollLoop(ctx)

	port := envOr("PORT", "8080")
	httpServer := &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	}()

	log.Printf("listening on http://0.0.0.0:%s", port)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
