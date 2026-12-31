package terminalwire

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/term"
)

const maxSessionSize = 10 * 1024 * 1024

func (c *Client) handleResource(msg Message) error {
	name, _ := msg["name"].(string)
	command, _ := msg["command"].(string)
	params, _ := msg["parameters"].(map[string]interface{})

	switch name {
	case "stdout":
		return c.handleIO(os.Stdout, name, command, params)
	case "stderr":
		return c.handleIO(os.Stderr, name, command, params)
	case "stdin":
		if c.stdinMode == stdinUpload && command == "read_bytes" &&
			msg["action"] == "command" && params != nil && len(params) == 0 {
			c.stdinMode = stdinDisabled // One attempt, even if the read fails.
			return c.readImportBytes()
		}
		if c.stdinMode == stdinPrompts && command != "read_bytes" {
			return c.handlePrompt(command)
		}
		return c.fail(name, "stdin_unavailable")
	case "browser":
		return c.handleBrowser(params)
	case "session":
		if msg["action"] != "command" || command != "load" || params == nil || len(params) != 0 {
			return c.fail("session", "session unavailable")
		}
		return c.loadSession()
	case "file":
		return c.handleFile(command, params)
	case "directory":
		return c.handleDirectory(command, params)
	case "environment_variable":
		return c.handleEnvVar(command, params)
	default:
		return fmt.Errorf("unknown resource: %s", name)
	}
}

// stdout / stderr — identical logic, different file descriptor
func (c *Client) handleIO(w *os.File, name, command string, params map[string]interface{}) error {
	data, _ := params["data"].(string)
	var err error
	switch command {
	case "print":
		_, err = fmt.Fprint(w, data)
	case "print_line":
		_, err = fmt.Fprintln(w, data)
	}
	if err != nil {
		c.outputErr = err
		return c.fail(name, err.Error())
	}
	return c.succeed(name, nil)
}

type stdinMode uint8

const (
	stdinDisabled stdinMode = iota
	stdinPrompts
	stdinUpload
)

// The server validates import options. Only one literal --file - opts in to upload.
func stdinFor(args []string) stdinMode {
	if len(args) < 2 || args[0] != "pax" {
		return stdinPrompts
	}
	if args[1] == "import-resume" || args[1] == "import-status" {
		return stdinDisabled
	}
	if args[1] != "import" {
		return stdinPrompts
	}

	mode := stdinDisabled
	for i := 2; i < len(args); i++ {
		switch {
		case args[i] == "--" || strings.HasPrefix(args[i], "--file="):
			return stdinDisabled
		case args[i] == "--file":
			if mode == stdinUpload || i+1 == len(args) || args[i+1] != "-" {
				return stdinDisabled
			}
			mode = stdinUpload
		}
	}
	return mode
}

func (c *Client) readImportBytes() error {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return c.fail("stdin", "stdin_unavailable")
	}

	const maxBytes = 10 << 20
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxBytes+1))
	switch {
	case err != nil:
		return c.fail("stdin", "stdin_read_failed")
	case len(data) == 0:
		return c.fail("stdin", "stdin_empty")
	case len(data) > maxBytes:
		return c.fail("stdin", "stdin_too_large")
	}
	return c.succeed("stdin", data)
}

func (c *Client) handlePrompt(command string) error {
	switch command {
	case "read_line":
		line, err := c.stdinReader.ReadString('\n')
		if err != nil {
			return c.fail("stdin", err.Error())
		}
		return c.succeed("stdin", line)
	case "read_password":
		pw, err := term.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			return c.fail("stdin", err.Error())
		}
		if term.IsTerminal(int(os.Stderr.Fd())) {
			if _, err := fmt.Fprintln(os.Stderr); err != nil {
				c.outputErr = err
			}
		}
		return c.succeed("stdin", string(pw))
	default:
		return c.succeed("stdin", nil)
	}
}

// browser
func (c *Client) handleBrowser(params map[string]interface{}) error {
	if urlStr, ok := params["url"].(string); ok {
		if !strings.HasPrefix(urlStr, "https://") && !strings.HasPrefix(urlStr, "http://") {
			return c.fail("browser", "access denied: only http/https URLs allowed")
		}
		openBrowser(urlStr)
	}
	return c.succeed("browser", nil)
}

func (c *Client) loadSession() error {
	path := filepath.Join(c.storagePath, "session.jwt")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSessionSize {
		return c.fail("session", "session unavailable")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c.fail("session", "session unavailable")
	}
	return c.succeed("session", string(data))
}

// file
func (c *Client) handleFile(command string, params map[string]interface{}) error {
	if command == "read" {
		return c.fail("file", "file reads are not supported")
	}
	pathStr := expandPath(paramStr(params, "path"))

	if !c.isAllowedPath(pathStr) {
		return c.fail("file", "access denied: path outside storage")
	}

	switch command {
	case "write", "append":
		// Ruby's ASCII-8BIT strings arrive as MessagePack bin, not str.
		var data []byte
		switch content := params["content"].(type) {
		case []byte:
			data = content
		case string:
			data = []byte(content)
		default:
			return c.fail("file", "file content must be text or binary")
		}

		flag := os.O_APPEND
		if command == "write" {
			flag = os.O_TRUNC
			if err := os.MkdirAll(filepath.Dir(pathStr), 0755); err != nil {
				return c.fail("file", err.Error())
			}
		}
		f, err := os.OpenFile(pathStr, flag|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			return c.fail("file", err.Error())
		}
		_, writeErr := f.Write(data)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return c.fail("file", err.Error())
		}
		return c.succeed("file", nil)
	case "delete":
		if err := os.Remove(pathStr); err != nil {
			return c.fail("file", err.Error())
		}
		return c.succeed("file", nil)
	case "exist":
		_, err := os.Stat(pathStr)
		return c.succeed("file", err == nil)
	case "change_mode":
		mode, ok := wireInt(params["mode"], 0777)
		if !ok {
			return c.fail("file", "mode must be an integer from 0000 to 0777 (octal)")
		}
		if err := os.Chmod(pathStr, os.FileMode(mode)); err != nil {
			return c.fail("file", err.Error())
		}
		return c.succeed("file", nil)
	default:
		return c.succeed("file", nil)
	}
}

// directory
func (c *Client) handleDirectory(command string, params map[string]interface{}) error {
	pathStr := expandPath(paramStr(params, "path"))

	if !c.isAllowedPath(pathStr) {
		return c.fail("directory", "access denied: path outside storage")
	}

	switch command {
	case "list":
		matches, err := filepath.Glob(pathStr)
		if err != nil {
			return c.fail("directory", err.Error())
		}
		return c.succeed("directory", matches)
	case "create":
		if err := os.MkdirAll(pathStr, 0755); err != nil {
			return c.fail("directory", err.Error())
		}
		return c.succeed("directory", nil)
	case "exist":
		info, err := os.Stat(pathStr)
		return c.succeed("directory", err == nil && info.IsDir())
	case "delete":
		if err := os.Remove(pathStr); err != nil {
			return c.fail("directory", err.Error())
		}
		return c.succeed("directory", nil)
	default:
		return c.succeed("directory", nil)
	}
}

// environment_variable
var allowedEnvVars = map[string]bool{
	"TERMINALWIRE_HOME": true,
	"MICEPAD_HOME":      true,
}

func (c *Client) handleEnvVar(command string, params map[string]interface{}) error {
	name := paramStr(params, "name")
	if command == "read" {
		if !allowedEnvVars[name] {
			return c.fail("environment_variable", "access denied: env var not allowed")
		}
		return c.succeed("environment_variable", os.Getenv(name))
	}
	return c.succeed("environment_variable", nil)
}

// helpers

func paramStr(params map[string]interface{}, key string) string {
	v, _ := params[key].(string)
	return v
}

func expandPath(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, path[2:])
	}
	// Server sends paths relative to the micepad home directory
	if !filepath.IsAbs(path) {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".micepad", path)
	}
	return path
}

// isAllowedPath checks that the resolved path is within the storage directory.
// Prevents a compromised server from reading/writing arbitrary files.
func (c *Client) isAllowedPath(path string) bool {
	cleaned := filepath.Clean(path)
	return strings.HasPrefix(cleaned, c.storagePath)
}

func openBrowser(url string) {
	var cmd string
	var args []string

	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
	case "linux":
		cmd = "xdg-open"
	case "windows":
		cmd = "rundll32"
		args = []string{"url.dll,FileProtocolHandler"}
	}

	args = append(args, url)
	exec.Command(cmd, args...).Start()
}
