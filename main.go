package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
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

func run(args []string) error {
	name, args, err := extractEnvFlag(args)
	if err != nil {
		return err
	}
	var command string
	if len(args) > 0 {
		command = args[0]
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
			return handleConfigure(cfg, name, args[1:])
		}
		target, err = cfg.Target(name)
	}
	if err != nil {
		return err
	}

	switch command {
	case "-v", "--version", "version":
		fmt.Printf("micepad %s (%s)\n", version, commit)
		if command == "version" {
			fmt.Printf("Env:     %s\n", target.Name)
			fmt.Printf("Server:  %s\n", target.URL)
			fmt.Printf("Config:  %s\n", config.Path())
			fmt.Printf("Storage: %s\n", config.Dir())
		}
		return nil
	case "update":
		handleUpdate()
		return nil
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

func isEnvFlag(arg string) bool {
	key, _, _ := strings.Cut(arg, "=")
	return key == "-e" || key == "--env"
}

func extractEnvFlag(args []string) (string, []string, error) {
	var name string
	remaining := make([]string, 0, len(args))
	literal := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			literal = true
		}
		if !isEnvFlag(arg) {
			remaining = append(remaining, arg)
			continue
		}
		_, value, inline := strings.Cut(arg, "=")
		if literal {
			// Only a trailing bare flag was literal in older clients.
			if !inline && i+1 == len(args) {
				return name, append(remaining, arg), nil
			}
			return "", nil, fmt.Errorf("put the environment selector before --")
		}
		if !inline {
			i++
			if i == len(args) || isEnvFlag(args[i]) {
				return "", nil, fmt.Errorf("%s requires an environment name; use %s=NAME for a literal flag name", arg, arg)
			}
			value = args[i]
		}
		if strings.TrimSpace(value) == "" {
			return "", nil, fmt.Errorf("-e/--env requires a nonblank environment name")
		}
		if name != "" && name != value {
			return "", nil, fmt.Errorf("conflicting environment selectors %q and %q", name, value)
		}
		name = value
	}
	return name, remaining, nil
}

var errEnvUsage = errors.New(`Usage:
  micepad env [list|ls]      List environments (★ active)
  micepad env add NAME URL   Add or replace an environment
  micepad env remove NAME    Remove an inactive environment or built-in override (alias: rm)
  micepad env use NAME       Switch active environment`)

func handleEnv(cfg *config.Config, selector string, args []string) error {
	if selector != "" {
		if _, err := cfg.Target(selector); err != nil {
			return err
		}
	}
	if len(args) == 0 || len(args) == 1 && (args[0] == "list" || args[0] == "ls") {
		fmt.Print(cfg.FormatEnvList())
		return nil
	}
	if len(args) < 2 {
		return errEnvUsage
	}
	name := args[1]
	if selector != "" && selector != name {
		return fmt.Errorf("environment selector %q conflicts with %q", selector, name)
	}
	var message string
	switch {
	case args[0] == "add" && len(args) == 3:
		if err := cfg.SetURL(name, args[2]); err != nil {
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
		return errEnvUsage
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Println(message)
	return nil
}

func handleConfigure(cfg *config.Config, name string, args []string) error {
	var raw string
	interactive := len(args) == 0
	switch {
	case len(args) == 2 && args[0] == "--url":
		if _, err := cfg.Lookup(name); err != nil {
			return err
		}
		raw = args[1]
	case interactive:
		target, err := cfg.Target(name)
		if err != nil {
			return err
		}
		fmt.Printf("Server URL for %q [%s]: ", name, target.URL)
		input, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		raw = strings.TrimSpace(input)
	default:
		return fmt.Errorf("usage: micepad configure [--url URL]")
	}
	if !interactive || raw != "" {
		if err := cfg.SetURL(name, raw); err != nil {
			return err
		}
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	if interactive {
		fmt.Printf("Configuration saved to %s\n", config.Path())
	} else {
		fmt.Printf("URL for %q set to %s\n", name, raw)
	}
	return nil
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

func handleUpdate() {
	fmt.Printf("Current version: %s (%s)\n", version, commit)

	if version != "dev" {
		fmt.Println("Checking for updates...")
		latest, err := getLatestVersion()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Could not check latest version: %v\n", err)
			fmt.Fprintln(os.Stderr, "Proceeding with update anyway...")
		} else if !isNewer(latest, version) {
			fmt.Printf("Already up to date (v%s)\n", version)
			updateSkill()
			return
		} else {
			fmt.Printf("New version available: v%s → v%s\n", version, latest)
		}
	}

	cmd := exec.Command("bash", "-c", fmt.Sprintf("curl -fsSL %s | bash", installScript))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		os.Exit(1)
	}
}

func updateSkill() {
	output, err := exec.Command("npx", "-y", "skills", "check").CombinedOutput()
	if err != nil {
		return
	}

	if !strings.Contains(string(output), "update(s) available") {
		fmt.Println("Skills already up to date.")
		return
	}

	fmt.Println("Updating Micepad skills for Claude Code...")
	cmd := exec.Command("npx", "-y", "skills", "update")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Skill update skipped (non-critical)")
	}
}
