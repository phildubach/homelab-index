package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultTheme        = "catppuccin-mocha"
	DefaultPollInterval = 60
)

type Document struct {
	Title        string   `yaml:"title" json:"title"`
	Theme        string   `yaml:"theme,omitempty" json:"theme,omitempty"`
	PollInterval int      `yaml:"poll_interval,omitempty" json:"poll_interval,omitempty"`
	Root         Category `yaml:"root" json:"root"`
}

type Item struct {
	Type         string `yaml:"type" json:"type"`
	ID           string `yaml:"-" json:"id"`
	Name         string `yaml:"name" json:"name"`
	URL          string `yaml:"url,omitempty" json:"url,omitempty"`
	Icon         string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Description  string `yaml:"description,omitempty" json:"description,omitempty"`
	HealthURL    string `yaml:"health_url,omitempty" json:"health_url,omitempty"`
	HealthMatch  string `yaml:"health_match,omitempty" json:"health_match,omitempty"`
	MatchIcon    string `yaml:"match_icon,omitempty" json:"match_icon,omitempty"`
	PollInterval int    `yaml:"poll_interval,omitempty" json:"poll_interval,omitempty"`
	Items        []Item `yaml:"items,omitempty" json:"items,omitempty"`
}

type Category struct {
	ID    string `yaml:"-" json:"id"`
	Name  string `yaml:"name" json:"name"`
	Icon  string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Items []Item `yaml:"items,omitempty" json:"items"`
}

func Load(path string) (Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return Document{}, err
	}
	return Parse(data)
}

func Parse(data []byte) (Document, error) {
	var doc Document
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Document{}, fmt.Errorf("invalid YAML: %w", err)
	}
	doc = Normalize(doc)
	if err := Validate(doc); err != nil {
		return Document{}, err
	}
	return doc, nil
}

func nameID(name string) string {
	id := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if r == ' ' || r == '-' || r == '_' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	result := strings.Trim(b.String(), "-")
	if result == "" {
		return "item"
	}
	return result
}

func Normalize(doc Document) Document {
	doc.Title = strings.TrimSpace(doc.Title)
	doc.Theme = strings.TrimSpace(doc.Theme)
	if doc.Theme == "" {
		doc.Theme = DefaultTheme
	}
	if doc.PollInterval == 0 {
		doc.PollInterval = DefaultPollInterval
	}

	doc.Root.Name = strings.TrimSpace(doc.Root.Name)
	doc.Root.Icon = strings.TrimSpace(doc.Root.Icon)
	if doc.Root.Items == nil {
		doc.Root.Items = []Item{}
	}

	used := map[string]bool{}
	allocateID := func(base string) string {
		id := base
		for n := 2; used[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		used[id] = true
		return id
	}

	rootBase := nameID(doc.Root.Name)
	if rootBase == "item" {
		rootBase = "home"
	}
	doc.Root.ID = allocateID(rootBase)

	var walk func([]Item)
	walk = func(items []Item) {
		for i := range items {
			item := &items[i]
			item.Type = strings.TrimSpace(item.Type)
			item.Name = strings.TrimSpace(item.Name)
			item.URL = strings.TrimSpace(item.URL)
			item.Icon = strings.TrimSpace(item.Icon)
			item.Description = strings.TrimSpace(item.Description)
			item.HealthURL = strings.TrimSpace(item.HealthURL)
			item.HealthMatch = strings.TrimSpace(item.HealthMatch)
			item.MatchIcon = strings.TrimSpace(item.MatchIcon)
			item.ID = allocateID(nameID(item.Name))

			switch item.Type {
			case "category":
				item.URL = ""
				item.Description = ""
				item.HealthURL = ""
				item.HealthMatch = ""
				item.MatchIcon = ""
				item.PollInterval = 0
				walk(item.Items)
			case "link":
				item.HealthURL = ""
				item.HealthMatch = ""
				item.MatchIcon = ""
				item.PollInterval = 0
				item.Items = nil
			case "link_checked":
				item.Items = nil
			}
		}
	}
	walk(doc.Root.Items)
	return doc
}

func Default() Document {
	return Document{
		Title:        "Home Lab",
		Theme:        DefaultTheme,
		PollInterval: DefaultPollInterval,
		Root: Category{
			ID:    "home",
			Name:  "Home",
			Items: []Item{},
		},
	}
}

func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("must be a valid http:// or https:// URL")
	}
	return nil
}

func Validate(doc Document) error {
	if strings.TrimSpace(doc.Title) == "" {
		return fmt.Errorf("title is required")
	}
	switch doc.Theme {
	case "catppuccin-latte", "catppuccin-frappe", "catppuccin-macchiato", "catppuccin-mocha":
	default:
		return fmt.Errorf("unsupported theme %q", doc.Theme)
	}
	if doc.PollInterval < 0 {
		return fmt.Errorf("poll_interval cannot be negative")
	}
	if strings.TrimSpace(doc.Root.ID) == "" || strings.TrimSpace(doc.Root.Name) == "" {
		return fmt.Errorf("root category requires id and name")
	}
	seen := map[string]bool{}
	addID := func(id string) error {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("an entry requires an id")
		}
		if seen[id] {
			return fmt.Errorf("duplicate id %q", id)
		}
		seen[id] = true
		return nil
	}
	if err := addID(doc.Root.ID); err != nil {
		return err
	}
	var walk func(catName string, items []Item) error
	walk = func(catName string, items []Item) error {
		for i, item := range items {
			if strings.TrimSpace(item.ID) == "" {
				return fmt.Errorf("item %d in %q requires an id", i+1, catName)
			}
			if err := addID(item.ID); err != nil {
				return err
			}
			switch item.Type {
			case "link", "link_checked":
				if strings.TrimSpace(item.Name) == "" {
					return fmt.Errorf("link %q requires a name", item.ID)
				}
				if strings.TrimSpace(item.URL) == "" {
					return fmt.Errorf("link %q requires a url", item.Name)
				}
				if err := validateHTTPURL(item.URL); err != nil {
					return fmt.Errorf("link %q has invalid url %q: %w", item.Name, item.URL, err)
				}
				if item.Type == "link_checked" && strings.TrimSpace(item.HealthURL) != "" {
					if err := validateHTTPURL(item.HealthURL); err != nil {
						return fmt.Errorf("link %q has invalid health_url %q: %w", item.Name, item.HealthURL, err)
					}
				}
				if item.Type == "link_checked" && strings.TrimSpace(item.HealthMatch) != "" {
					if _, err := regexp.Compile(item.HealthMatch); err != nil {
						return fmt.Errorf("link %q has invalid health_match %q: %w", item.Name, item.HealthMatch, err)
					}
				}
				if item.Type == "link_checked" && strings.TrimSpace(item.MatchIcon) != "" && strings.TrimSpace(item.HealthMatch) == "" {
					return fmt.Errorf("link %q has match_icon without health_match", item.Name)
				}
				if item.PollInterval < 0 {
					return fmt.Errorf("link %q has a negative poll_interval", item.Name)
				}
			case "category":
				if strings.TrimSpace(item.Name) == "" {
					return fmt.Errorf("category %q requires a name", item.ID)
				}
				if err := walk(item.Name, item.Items); err != nil {
					return err
				}
			default:
				return fmt.Errorf("item %q has unsupported type %q", item.Name, item.Type)
			}
		}
		return nil
	}
	return walk(doc.Root.Name, doc.Root.Items)
}

func Marshal(doc Document) ([]byte, error) {
	doc = Normalize(doc)
	if err := Validate(doc); err != nil {
		return nil, err
	}
	return yaml.Marshal(doc)
}

func Save(path string, doc Document) error {
	data, err := Marshal(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".index-*.yaml")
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
	return os.Rename(tmpName, path)
}
