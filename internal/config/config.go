package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type Environment struct {
	URL string `json:"url"`
}

type Config struct {
	CurrentEnv   string                 `json:"current_env"`
	Environments map[string]Environment `json:"environments"`
}

func Dir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".micepad")
}

func Path() string {
	return filepath.Join(Dir(), "config.json")
}

var builtins = map[string]Environment{
	"prod":  {URL: "wss://studio.micepad.co/terminal"},
	"alpha": {URL: "wss://launchpad.micepad.co/terminal"},
	"dev":   {URL: "ws://localhost:3000/terminal"},
}

func Load() (*Config, error) {
	cfg := &Config{Environments: maps.Clone(builtins)}
	data, err := os.ReadFile(Path())
	if os.IsNotExist(err) {
		cfg.CurrentEnv = "prod"
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}

	// Decode over the built-ins so configured URLs (including invalid ones) win.
	file := &struct {
		*Config
		LegacyURL string `json:"url"`
	}{Config: cfg}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", Path(), err)
	}
	if file == nil || cfg.Environments == nil {
		return nil, fmt.Errorf("invalid configuration in %s", Path())
	}
	if file.LegacyURL != "" && cfg.CurrentEnv == "" && maps.Equal(cfg.Environments, builtins) {
		for name, env := range builtins {
			if env.URL == file.LegacyURL {
				cfg.CurrentEnv = name
				return cfg, nil
			}
		}
		cfg.CurrentEnv = "custom"
		cfg.Environments["custom"] = Environment{URL: file.LegacyURL}
	}
	return cfg, nil
}

func (c *Config) Save() error {
	if err := os.MkdirAll(Dir(), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(Path(), data, 0644)
}

// A target is the validated endpoint and the source to report alongside it.
type Target struct {
	Name string
	URL  *url.URL
}

func ParseTarget(name, raw string) (Target, error) {
	if strings.TrimSpace(name) == "" {
		return Target{}, fmt.Errorf("environment name cannot be blank")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.User != nil ||
		strings.Contains(raw, "#") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return Target{}, fmt.Errorf("invalid server URL for %q: expected a ws:// or wss:// URL", name)
	}
	host := u.Hostname()
	if strings.Trim(host, ".") == "" || strings.HasSuffix(u.Host, ":") ||
		(strings.Contains(host, ":") && !strings.HasPrefix(u.Host, "[")) {
		return Target{}, fmt.Errorf("invalid server host for %q", name)
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return Target{}, fmt.Errorf("invalid server URL query for %q", name)
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return Target{}, fmt.Errorf("invalid server port for %q", name)
		}
	}
	return Target{Name: name, URL: u}, nil
}

func (c *Config) Target(name string) (Target, error) {
	env, ok := c.Environments[name]
	if !ok {
		return Target{}, fmt.Errorf("environment %q not found; run 'micepad env' to list environments", name)
	}
	return ParseTarget(name, env.URL)
}

func (c *Config) SetURL(name, raw string) error {
	if _, err := ParseTarget(name, raw); err != nil {
		return err
	}
	c.Environments[name] = Environment{URL: raw}
	return nil
}

func (c *Config) RemoveEnv(name string) error {
	if _, builtin := builtins[name]; builtin {
		return fmt.Errorf("cannot remove built-in environment %q; replace its URL with 'micepad env add %s URL'", name, name)
	}
	if name == c.CurrentEnv {
		return fmt.Errorf("cannot remove active environment %q — switch first with: micepad env use <name>", name)
	}
	if _, ok := c.Environments[name]; !ok {
		return fmt.Errorf("environment %q not found", name)
	}
	delete(c.Environments, name)
	return nil
}

func (c *Config) FormatEnvList() string {
	names := make([]string, 0, len(c.Environments))
	for name := range c.Environments {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	for _, name := range names {
		marker := "  "
		if name == c.CurrentEnv {
			marker = "★ "
		}
		fmt.Fprintf(&b, "%s%-8s %s\n", marker, name, c.Environments[name].URL)
	}
	return b.String()
}
