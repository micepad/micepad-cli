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
	// Only omitted fields can default to prod. Explicit null or blank targets must not.
	file := &struct {
		CurrentEnv   json.RawMessage        `json:"current_env"`
		LegacyURL    json.RawMessage        `json:"url"`
		Environments map[string]Environment `json:"environments"`
	}{Environments: maps.Clone(builtins)}
	data, err := os.ReadFile(Path())
	if err == nil {
		if err := json.Unmarshal(data, &file); err != nil {
			return nil, fmt.Errorf("invalid %s: %w", Path(), err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if file == nil || file.Environments == nil {
		return nil, fmt.Errorf("invalid configuration in %s", Path())
	}
	var legacy string
	if file.LegacyURL != nil {
		if err := json.Unmarshal(file.LegacyURL, &legacy); err != nil {
			return nil, fmt.Errorf("invalid url in %s: %w", Path(), err)
		}
	}
	cfg := &Config{Environments: file.Environments}
	switch {
	case file.CurrentEnv != nil:
		if err := json.Unmarshal(file.CurrentEnv, &cfg.CurrentEnv); err != nil {
			return nil, fmt.Errorf("invalid current_env in %s: %w", Path(), err)
		}
	case file.LegacyURL != nil:
		if strings.TrimSpace(legacy) == "" {
			return nil, fmt.Errorf("invalid legacy url in %s", Path())
		}
		cfg.CurrentEnv = "custom"
		for name, env := range builtins {
			if env.URL == legacy {
				cfg.CurrentEnv = name
				break
			}
		}
		if env, exists := cfg.Environments[cfg.CurrentEnv]; exists && env.URL != legacy {
			return nil, fmt.Errorf("legacy url conflicts with environment %q in %s", cfg.CurrentEnv, Path())
		}
		cfg.Environments[cfg.CurrentEnv] = Environment{URL: legacy}
	default:
		cfg.CurrentEnv = "prod"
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
		strings.Contains(raw, "#") || strings.IndexFunc(u.Host, unicode.IsSpace) >= 0 {
		return Target{}, fmt.Errorf("invalid server URL for %q: expected a ws:// or wss:// URL", name)
	}
	host := u.Hostname()
	if strings.Trim(host, ".") == "" || strings.HasSuffix(u.Host, ":") ||
		(strings.Contains(host, ":") && !strings.HasPrefix(u.Host, "[")) {
		return Target{}, fmt.Errorf("invalid server host for %q", name)
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil || strings.IndexFunc(u.RawQuery, unicode.IsSpace) >= 0 {
		return Target{}, fmt.Errorf("invalid server URL query for %q", name)
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return Target{}, fmt.Errorf("invalid server port for %q", name)
		}
	}
	return Target{Name: name, URL: u}, nil
}

func (c *Config) lookup(name string) (Environment, error) {
	env, ok := c.Environments[name]
	if !ok {
		return Environment{}, fmt.Errorf("environment %q not found; run 'micepad env' to list environments", name)
	}
	return env, nil
}

func (c *Config) Target(name string) (Target, error) {
	env, err := c.lookup(name)
	if err != nil {
		return Target{}, err
	}
	return ParseTarget(name, env.URL)
}

func (c *Config) SetURL(name, raw string, allowNew bool) error {
	if !allowNew {
		if _, err := c.lookup(name); err != nil {
			return err
		}
	}
	if _, err := ParseTarget(name, raw); err != nil {
		return err
	}
	c.Environments[name] = Environment{URL: raw}
	return nil
}

func (c *Config) RemoveEnv(name string) (string, error) {
	if name == c.CurrentEnv {
		return "", fmt.Errorf("cannot remove active environment %q — switch first with: micepad env use <name>", name)
	}
	env, err := c.lookup(name)
	if err != nil {
		return "", err
	}
	builtin, ok := builtins[name]
	if ok && env == builtin {
		return "", fmt.Errorf("built-in environment %q has no override to remove", name)
	}
	delete(c.Environments, name)
	return builtin.URL, nil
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
