package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeAvoidsIDCollisions(t *testing.T) {
	doc := Document{
		Title: "Lab",
		Root: Category{
			Name: "Home",
			Items: []Item{
				{Type: "link", Name: "Server", URL: "http://192.168.1.1"},
				{Type: "link", Name: "Server", URL: "http://192.168.1.2"},
				{Type: "link", Name: "Server 2", URL: "http://192.168.1.3"},
				{Type: "link", Name: "Home", URL: "http://192.168.1.4"},
			},
		},
	}

	normalized := Normalize(doc)
	if err := Validate(normalized); err != nil {
		t.Fatalf("expected valid normalized document, got error: %v", err)
	}

	ids := map[string]bool{normalized.Root.ID: true}
	for _, item := range normalized.Root.Items {
		if ids[item.ID] {
			t.Fatalf("duplicate ID generated: %q", item.ID)
		}
		ids[item.ID] = true
	}
}

func TestNormalizeDefaultsAndTrims(t *testing.T) {
	doc := Document{
		Title: "  My Lab  ",
		Root: Category{
			Name: "  Start  ",
			Items: []Item{
				{
					Type:        "link",
					Name:        "  Router  ",
					URL:         "  http://192.168.1.1  ",
					Icon:        "  mdi:router-network  ",
					HealthURL:   "http://should-be-cleared",
					HealthMatch: `"should-be-cleared"`,
					MatchIcon:   "mdi:should-be-cleared",
					PollInterval: 10,
				},
			},
		},
	}

	normalized := Normalize(doc)
	if normalized.Theme != DefaultTheme {
		t.Fatalf("expected default theme %q, got %q", DefaultTheme, normalized.Theme)
	}
	if normalized.PollInterval != DefaultPollInterval {
		t.Fatalf("expected default poll interval %d, got %d", DefaultPollInterval, normalized.PollInterval)
	}
	if normalized.Title != "My Lab" || normalized.Root.Name != "Start" || normalized.Root.ID != "start" {
		t.Fatalf("unexpected root normalization: %+v", normalized)
	}
	item := normalized.Root.Items[0]
	if item.URL != "http://192.168.1.1" || item.HealthURL != "" || item.HealthMatch != "" || item.MatchIcon != "" || item.PollInterval != 0 {
		t.Fatalf("unexpected link normalization: %+v", item)
	}
}

func TestValidateRejectsInvalidURLsAndValues(t *testing.T) {
	cases := []struct {
		name    string
		doc     Document
		wantErr string
	}{
		{
			name: "missing scheme",
			doc: Document{
				Title: "Lab", Theme: DefaultTheme, PollInterval: 60,
				Root: Category{ID: "home", Name: "Home", Items: []Item{
					{Type: "link", ID: "router", Name: "Router", URL: "192.168.1.1"},
				}},
			},
			wantErr: "invalid url",
		},
		{
			name: "javascript scheme",
			doc: Document{
				Title: "Lab", Theme: DefaultTheme, PollInterval: 60,
				Root: Category{ID: "home", Name: "Home", Items: []Item{
					{Type: "link", ID: "xss", Name: "XSS", URL: "javascript:alert(1)"},
				}},
			},
			wantErr: "invalid url",
		},
		{
			name: "invalid health_url",
			doc: Document{
				Title: "Lab", Theme: DefaultTheme, PollInterval: 60,
				Root: Category{ID: "home", Name: "Home", Items: []Item{
					{Type: "link_checked", ID: "app", Name: "App", URL: "http://192.168.1.10", HealthURL: "/health"},
				}},
			},
			wantErr: "invalid health_url",
		},
		{
			name: "negative poll_interval",
			doc: Document{
				Title: "Lab", Theme: DefaultTheme, PollInterval: -5,
				Root: Category{ID: "home", Name: "Home"},
			},
			wantErr: "poll_interval cannot be negative",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.doc)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestHealthMatchValidatesAndRoundTrips(t *testing.T) {
	doc := Document{
		Title: "Lab", Theme: DefaultTheme, PollInterval: 60,
		Root: Category{ID: "home", Name: "Home", Items: []Item{
			{Type: "link_checked", ID: "plug", Name: "Plug", URL: "http://192.168.1.50", HealthURL: "http://192.168.1.50/cm?cmnd=Power", HealthMatch: `"POWER"\s*:\s*"ON"`, MatchIcon: "mdi:lightbulb"},
		}},
	}
	normalized := Normalize(doc)
	if err := Validate(normalized); err != nil {
		t.Fatalf("expected valid document, got: %v", err)
	}
	data, err := Marshal(normalized)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	loaded, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := loaded.Root.Items[0].HealthMatch; got != `"POWER"\s*:\s*"ON"` {
		t.Fatalf("health_match did not round-trip: %q", got)
	}
	if got := loaded.Root.Items[0].MatchIcon; got != "mdi:lightbulb" {
		t.Fatalf("match_icon did not round-trip: %q", got)
	}

	invalid := normalized
	invalid.Root.Items[0].HealthMatch = `"POWER(`
	if err := Validate(invalid); err == nil || !strings.Contains(err.Error(), "invalid health_match") {
		t.Fatalf("expected invalid health_match error, got %v", err)
	}

	orphan := normalized
	orphan.Root.Items[0].HealthMatch = ""
	if err := Validate(orphan); err == nil || !strings.Contains(err.Error(), "match_icon without health_match") {
		t.Fatalf("expected match_icon-without-health_match error, got %v", err)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "index.yaml")
	doc := Document{
		Title:        "Homelab",
		Theme:        "catppuccin-frappe",
		PollInterval: 45,
		Root: Category{
			Name: "Home",
			Items: []Item{
				{
					Type:         "link_checked",
					Name:         "Grafana",
					URL:          "https://grafana.local",
					HealthURL:    "https://grafana.local/api/health",
					PollInterval: 15,
				},
			},
		},
	}

	if err := Save(path, doc); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Title != doc.Title || loaded.Theme != doc.Theme || loaded.PollInterval != doc.PollInterval {
		t.Fatalf("loaded metadata mismatch: %+v", loaded)
	}
	if len(loaded.Root.Items) != 1 || loaded.Root.Items[0].ID != "grafana" {
		t.Fatalf("loaded items mismatch: %+v", loaded.Root.Items)
	}
}

func TestLoadMissingFileReturnsDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	doc, err := Load(path)
	if err != nil {
		t.Fatalf("expected default doc for missing file, got error: %v", err)
	}
	if doc.Root.ID != "home" || doc.Theme != DefaultTheme {
		t.Fatalf("unexpected default doc: %+v", doc)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Load should not create the file")
	}
}

func TestExampleConfigValidates(t *testing.T) {
	doc, err := Load(filepath.Join("..", "..", "index.yaml.example"))
	if err != nil {
		t.Fatalf("index.yaml.example failed to load: %v", err)
	}
	if len(doc.Root.Items) == 0 {
		t.Fatalf("expected items in index.yaml.example")
	}
}
