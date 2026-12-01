package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type CertInfo struct {
	Name     string    `json:"name"`
	Subject  string    `json:"subject"`
	NotAfter time.Time `json:"not_after"`
}

func isCertFilename(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\`) || filepath.Base(name) != name {
		return false
	}
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".crt") || strings.HasSuffix(lower, ".pem")
}

func sanitizeCertName(raw string) string {
	base := filepath.Base(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	name := strings.TrimLeft(b.String(), ".-")
	if name == "" {
		return "ca.crt"
	}
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".crt"), strings.HasSuffix(lower, ".pem"):
		return name
	case strings.HasSuffix(lower, ".cer"):
		return name[:len(name)-4] + ".crt"
	default:
		return name + ".crt"
	}
}

func parsePEMCerts(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if strings.Contains(block.Type, "PRIVATE KEY") {
			return nil, fmt.Errorf("file contains a private key; upload only public CA certificates")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("invalid certificate: %w", err)
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, fmt.Errorf("no valid PEM certificates found")
	}
	return certs, nil
}

func certSubjectLabel(cert *x509.Certificate) string {
	if cn := strings.TrimSpace(cert.Subject.CommonName); cn != "" {
		return cn
	}
	if len(cert.Subject.Organization) > 0 && strings.TrimSpace(cert.Subject.Organization[0]) != "" {
		return strings.TrimSpace(cert.Subject.Organization[0])
	}
	if s := strings.TrimSpace(cert.Subject.String()); s != "" {
		return s
	}
	return "Unnamed certificate"
}

func loadCustomCerts(caDir string) (*x509.CertPool, []CertInfo) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	list := []CertInfo{}
	entries, err := os.ReadDir(caDir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("could not read CA directory %q: %v", caDir, err)
		}
		return pool, list
	}
	for _, entry := range entries {
		if entry.IsDir() || !isCertFilename(entry.Name()) {
			continue
		}
		fullPath := filepath.Join(caDir, entry.Name())
		data, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			log.Printf("could not read CA certificate %q: %v", entry.Name(), readErr)
			continue
		}
		certs, parseErr := parsePEMCerts(data)
		if parseErr != nil {
			log.Printf("skipping invalid CA certificate %q: %v", entry.Name(), parseErr)
			continue
		}
		pool.AppendCertsFromPEM(data)
		list = append(list, CertInfo{
			Name:     entry.Name(),
			Subject:  certSubjectLabel(certs[0]),
			NotAfter: certs[0].NotAfter,
		})
	}
	return pool, list
}

func buildHTTPClient(caDir string) *http.Client {
	pool, _ := loadCustomCerts(caDir)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
	}
}

func saveCertFile(caDir, name string, data []byte) error {
	if err := os.MkdirAll(caDir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(caDir, ".ca-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(caDir, name))
}

func (s *Server) caDir() string {
	return filepath.Join(filepath.Dir(s.configPath), "ca")
}

func (s *Server) getHTTPClient() *http.Client {
	s.clientMu.RLock()
	client := s.httpClient
	s.clientMu.RUnlock()
	return client
}

func (s *Server) reloadHTTPClient() {
	if s.customClient {
		return
	}
	next := buildHTTPClient(s.caDir())
	s.clientMu.Lock()
	prev := s.httpClient
	s.httpClient = next
	s.clientMu.Unlock()
	if prev != nil {
		prev.CloseIdleConnections()
	}
}

func (s *Server) repollAll() {
	s.statusMu.Lock()
	s.nextPoll = map[string]time.Time{}
	s.statusMu.Unlock()
	s.pollDue(time.Now())
}

func (s *Server) listCerts(w http.ResponseWriter, r *http.Request) {
	_, certs := loadCustomCerts(s.caDir())
	writeJSON(w, http.StatusOK, certs)
}

func (s *Server) uploadCert(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read certificate file"})
		return
	}
	if _, err := parsePEMCerts(data); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	name := sanitizeCertName(r.URL.Query().Get("name"))
	if err := saveCertFile(s.caDir(), name, data); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.reloadHTTPClient()
	s.repollAll()
	_, certs := loadCustomCerts(s.caDir())
	writeJSON(w, http.StatusOK, certs)
}

func (s *Server) deleteCert(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !isCertFilename(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid certificate name"})
		return
	}
	if err := os.Remove(filepath.Join(s.caDir(), name)); err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "certificate not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.reloadHTTPClient()
	s.repollAll()
	_, certs := loadCustomCerts(s.caDir())
	writeJSON(w, http.StatusOK, certs)
}
