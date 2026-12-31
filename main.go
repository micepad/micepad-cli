package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/micepad/micepad-cli/internal/config"
	"github.com/micepad/micepad-cli/internal/terminalwire"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func printf(format string, args ...any) error {
	_, err := fmt.Printf(format, args...)
	return err
}

func run(args []string) error {
	name, args, err := extractEnvFlag(args)
	var command string
	if len(args) > 0 {
		command = args[0]
	}
	if err != nil {
		if command == "configure" {
			return fmt.Errorf("%w\n%s", err, configureUsage)
		}
		return err
	}

	help := len(args) > 1 && (args[1] == "help" || args[1] == "-h" || args[1] == "--help")
	if command == "configure" {
		if help && len(args) == 2 {
			return printf("%s\n", configureUsage)
		}
		if len(args) != 3 || args[1] != "--url" || strings.TrimSpace(args[2]) == "" || strings.HasPrefix(args[2], "-") {
			return errors.New(configureUsage)
		}
	}
	if help {
		switch command {
		case "env":
			return printf("%s\n", envUsage)
		case "update":
			return printf("%s\n", updateUsage)
		case "-v", "--version", "version":
			return printf("Usage: micepad version (build and target) or micepad --version, -v (build only)\n")
		}
	}

	var target config.Target
	override := os.Getenv("MICEPAD_URL")
	switch {
	case name == "" && (command == "-v" || command == "--version" || command == "update"):
		// These local commands don't need a server or a config file.
	case name == "" && override != "" && command != "configure" && command != "env":
		target, err = config.ParseTarget("MICEPAD_URL override", override)
	default:
		var cfg *config.Config
		cfg, err = config.Load()
		if err != nil {
			return err
		}
		if command == "env" {
			return handleEnv(cfg, name, args[1:])
		}
		if name == "" {
			name = cfg.CurrentEnv
		}
		if command == "configure" {
			if err := cfg.SetURL(name, args[2], false); err != nil {
				return fmt.Errorf("%w\n%s", err, configureUsage)
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			return printf("URL for %q set to %s\n", name, args[2])
		}
		target, err = cfg.Target(name)
	}
	if err != nil {
		return err
	}

	switch command {
	case "-v", "--version", "version":
		if err := printf("micepad %s (%s)\n", version, commit); err != nil {
			return err
		}
		if command == "version" {
			return printf("Env:     %s\nServer:  %s\nConfig:  %s\nStorage: %s\n", target.Name, target.URL, config.Path(), config.Dir())
		}
		return nil
	case "update":
		if len(args) != 1 {
			return errors.New(updateUsage)
		}
		return handleUpdate()
	}

	client, err := terminalwire.Connect(target.URL, "micepad", version)
	if err != nil {
		return fmt.Errorf("connection failed: %w\nServer: %s\nEnvironment: %s\nRun 'micepad env' to see available environments.", err, target.URL, target.Name)
	}
	status, err := client.Run(args)
	if err != nil {
		return err
	}
	if status != 0 {
		os.Exit(status)
	}
	return nil
}

func extractEnvFlag(args []string) (string, []string, error) {
	var name string
	var err error
	remaining := make([]string, 0, len(args))
	literal := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			literal = true
		}
		key, value, inline := strings.Cut(arg, "=")
		if key != "-e" && key != "--env" {
			remaining = append(remaining, arg)
			continue
		}
		// Stripping a selector here would turn "--url -e NAME URL" into a valid edit.
		if len(remaining) == 2 && remaining[0] == "configure" && remaining[1] == "--url" {
			return "", remaining, errors.New("--url requires a URL before any environment selector")
		}
		if !inline && i+1 == len(args) {
			// A trailing bare flag can be a literal or the name in env use/rm.
			if literal || len(remaining) == 2 && remaining[0] == "env" {
				return name, append(remaining, arg), err
			}
			return "", remaining, fmt.Errorf("%s requires an environment name", arg)
		}
		if literal {
			return "", remaining, fmt.Errorf("put the environment selector before --")
		}
		if !inline {
			i++
			value = args[i]
		}
		// Keep scanning past invalid leading selectors for command-specific usage.
		if strings.TrimSpace(value) == "" {
			err = errors.New("-e/--env requires a nonblank environment name")
		} else if name != "" && name != value {
			err = fmt.Errorf("conflicting environment selectors %q and %q", name, value)
		}
		name = value
	}
	return name, remaining, err
}

const (
	updateUsage    = "Usage: micepad update\nCheck for and install updates."
	configureUsage = `Usage: micepad configure --url URL
Pass a ws:// or wss:// URL directly; configure does not read stdin.
Edit the active environment or select an existing one with -e NAME.
For a new environment, use 'micepad env add NAME URL'.`
	envUsage = `Usage:
  micepad env [list|ls]      List environments (★ active)
  micepad env add NAME URL   Add or replace an environment
  micepad env remove NAME    Remove an inactive environment or built-in override (alias: rm)
  micepad env use NAME       Switch active environment`
)

func handleEnv(cfg *config.Config, selector string, args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "list" || args[0] == "ls") {
		if selector != "" {
			if _, err := cfg.Target(selector); err != nil {
				return err
			}
		}
		return printf("%s", cfg.FormatEnvList())
	}
	if len(args) < 2 {
		return errors.New(envUsage)
	}
	name := args[1]
	if selector != "" && selector != name {
		return fmt.Errorf("environment selector %q conflicts with %q", selector, name)
	}
	var message string
	switch {
	case args[0] == "add" && len(args) == 3:
		if err := cfg.SetURL(name, args[2], selector == ""); err != nil {
			return err
		}
		message = fmt.Sprintf("Added environment %q → %s", name, args[2])
	case (args[0] == "remove" || args[0] == "rm") && len(args) == 2:
		restored, err := cfg.RemoveEnv(name)
		if err != nil {
			return err
		}
		if restored != "" {
			message = fmt.Sprintf("Removed override for %q; restored %s", name, restored)
		} else {
			message = fmt.Sprintf("Removed environment %q", name)
		}
	case args[0] == "use" && len(args) == 2:
		target, err := cfg.Target(name)
		if err != nil {
			return err
		}
		cfg.CurrentEnv = name
		message = fmt.Sprintf("Switched to %q → %s", name, target.URL)
	default:
		return errors.New(envUsage)
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	return printf("%s\n", message)
}

const (
	repo          = "micepad/micepad-cli"
	installScript = "https://github.com/" + repo + "/releases/latest/download/install.sh"
)

// isNewer returns true if latest is a higher semver than current.
func isNewer(latest, current string) bool {
	parse := func(v string) [3]int {
		parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
		var nums [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			nums[i], _ = strconv.Atoi(strings.SplitN(parts[i], "-", 2)[0])
		}
		return nums
	}
	l, c := parse(latest), parse(current)
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

func getLatestVersion() (string, error) {
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get("https://github.com/" + repo + "/releases/latest")
	if err != nil {
		return "", fmt.Errorf("network error (check connectivity)")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusMovedPermanently {
		return "", fmt.Errorf("unexpected response from GitHub (status %d)", resp.StatusCode)
	}

	location := resp.Header.Get("Location")
	if location == "" {
		return "", fmt.Errorf("no redirect from GitHub releases")
	}

	re := regexp.MustCompile(`/v?(\d+\.\d+\.\d+)$`)
	matches := re.FindStringSubmatch(location)
	if len(matches) < 2 {
		return "", fmt.Errorf("could not parse version from redirect URL")
	}
	return matches[1], nil
}

func handleUpdate() error {
	if err := printf("Current version: %s (%s)\n", version, commit); err != nil {
		return err
	}

	if version != "dev" {
		if err := printf("Checking for updates...\n"); err != nil {
			return err
		}
		latest, err := getLatestVersion()
		if err != nil {
			if _, err := fmt.Fprintf(os.Stderr, "Could not check latest version: %v\nProceeding with update anyway...\n", err); err != nil {
				return err
			}
		} else if !isNewer(latest, version) {
			if err := printf("Already up to date (v%s)\n", version); err != nil {
				return err
			}
			return updateSkill()
		} else if err := printf("New version available: v%s → v%s\n", version, latest); err != nil {
			return err
		}
	}

	download := exec.Command("curl", "-fsSL", installScript)
	download.Stderr = os.Stderr
	script, err := download.Output()
	if err != nil {
		return fmt.Errorf("download installer: %w", err)
	}
	if len(bytes.TrimSpace(script)) == 0 {
		return errors.New("downloaded installer is empty")
	}

	cmd := exec.Command("bash")
	cmd.Stdin = bytes.NewReader(script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("update failed: %w", err)
	}
	return nil
}

func updateSkill() error {
	output, err := exec.Command("npx", "-y", "skills", "check").CombinedOutput()
	if err != nil {
		return nil
	}

	if !strings.Contains(string(output), "update(s) available") {
		return printf("Skills already up to date.\n")
	}

	if err := printf("Updating Micepad skills for Claude Code...\n"); err != nil {
		return err
	}
	cmd := exec.Command("npx", "-y", "skills", "update")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		_, err = fmt.Fprintln(os.Stderr, "Skill update skipped (non-critical)")
		return err
	}
	return nil
}
