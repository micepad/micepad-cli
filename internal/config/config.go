package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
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

// Unmarshal calls this for each occurrence, including null. Only absence
// permits a default; repeated settings must agree on the decoded value.
type setting struct {
	key   string
	value string
	set   bool
}

func (s *setting) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if s.set && s.value != value {
		return fmt.Errorf("conflicting values for %s", s.key)
	}
	s.value, s.set = value, true
	return nil
}

type savedEnvironments map[string]Environment

func (envs savedEnvironments) define(name, raw string) error {
	if env, exists := envs[name]; exists && env.URL != raw {
		return fmt.Errorf("conflicting URLs for environment %q", name)
	}
	envs[name] = Environment{URL: raw}
	return nil
}

// Decoding directly into a map would discard earlier entries for the same name.
func (envs savedEnvironments) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if start, _ := d.Token(); start != json.Delim('{') {
		return fmt.Errorf("expected an environments object")
	}
	for d.More() {
		key, _ := d.Token()
		name := key.(string)
		entry := struct {
			URL setting `json:"url"`
		}{URL: setting{key: "url"}}
		if err := d.Decode(&entry); err != nil {
			return fmt.Errorf("environment %q: %w", name, err)
		}
		if err := envs.define(name, entry.URL.value); err != nil {
			return err
		}
	}
	return nil
}

func Load() (*Config, error) {
	file := &struct {
		CurrentEnv   setting           `json:"current_env"`
		LegacyURL    setting           `json:"url"`
		Environments savedEnvironments `json:"environments"`
	}{
		CurrentEnv:   setting{key: "current_env"},
		LegacyURL:    setting{key: "url"},
		Environments: make(savedEnvironments),
	}
	data, err := os.ReadFile(Path())
	if err == nil {
		if err := json.Unmarshal(data, &file); err != nil {
			return nil, fmt.Errorf("invalid %s: %w", Path(), err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if file == nil {
		return nil, fmt.Errorf("invalid configuration in %s", Path())
	}

	cfg := &Config{CurrentEnv: "prod", Environments: maps.Clone(builtins)}
	if file.CurrentEnv.set {
		cfg.CurrentEnv = file.CurrentEnv.value
	} else if file.LegacyURL.set {
		legacy := file.LegacyURL.value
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
		if err := file.Environments.define(cfg.CurrentEnv, legacy); err != nil {
			return nil, fmt.Errorf("legacy url in %s: %w", Path(), err)
		}
	}
	maps.Copy(cfg.Environments, file.Environments)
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

func validHost(u *url.URL) bool {
	host := u.Hostname()
	if host == "" || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(host, `[]<>"`) || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return false
	}
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6()
	}
	return !strings.Contains(host, ":") && !strings.HasPrefix(host, ".") && !strings.Contains(host, "..")
}

func ParseTarget(name, raw string) (Target, error) {
	if strings.TrimSpace(name) == "" {
		return Target{}, fmt.Errorf("environment name cannot be blank")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.User != nil || strings.Contains(raw, "#") {
		return Target{}, fmt.Errorf("invalid server URL for %q: expected a ws:// or wss:// URL", name)
	}
	if !validHost(u) {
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
