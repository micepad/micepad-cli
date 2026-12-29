package terminalwire

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestStdinFor(t *testing.T) {
	for want, commands := range map[stdinMode][]string{
		stdinUpload: {"pax import --file -", "pax import --json --file - --event-id 1"},
		stdinDisabled: {
			"pax import", "pax import --draft-id 42", "pax import local.xlsx",
			"pax import --file", "pax import --file local.xlsx", "pax import --file=-",
			"pax import --file - --file -", "pax import --file - --file=local.xlsx",
			"pax import --file local.xlsx --file -", "pax import --file=- --file -",
			"pax import -- --file -", "pax import --file - -- --file -",
			"pax import-resume --file -", "pax import-status --file -",
		},
		stdinPrompts: {
			"", "login", "pax", "pax list --file -", "pax export --json",
			"--account pax import --file -", "events list pax import --file -",
			"pax import-history", "events import-status",
		},
	} {
		for _, command := range commands {
			if got := stdinFor(strings.Fields(command)); got != want {
				t.Errorf("stdinFor(%q) = %v, want %v", command, got, want)
			}
		}
	}
}

type exchange struct {
	request  Message
	status   string
	response any
}

func TestStdin(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "micepad")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}

	stdin := func(command string) Message {
		return Message{"event": "resource", "name": "stdin", "action": "command", "command": command, "parameters": Message{}}
	}
	read := stdin("read_bytes")
	denied := exchange{read, "failure", "stdin_unavailable"}
	line := exchange{stdin("read_line"), "failure", "stdin_unavailable"}
	password := exchange{stdin("read_password"), "failure", "stdin_unavailable"}
	const upload = "pax import --account-id 12 --file - --event-id 34 --json"

	t.Run("only the byte request can consume input", func(t *testing.T) {
		data := []byte{0, 0xff, '\r', '\n', 0x80, 'x', 0}
		path := stdin("read_bytes")
		path["parameters"] = Message{"path": "local.xlsx"}
		action := stdin("read_bytes")
		action["action"] = "open"
		missing := stdin("read_bytes")
		delete(missing, "parameters")
		file := Message{"event": "resource", "name": "file", "action": "command", "command": "read", "parameters": Message{"path": "local.xlsx"}}

		runCLI(t, bin, upload, bytes.NewReader(data),
			line, password,
			exchange{file, "failure", "file reads are not supported"},
			exchange{path, "failure", "stdin_unavailable"},
			exchange{action, "failure", "stdin_unavailable"},
			exchange{missing, "failure", "stdin_unavailable"},
			exchange{read, "success", data}, denied, line, password)
	})

	const limit = 10 << 20
	data := bytes.Repeat([]byte{0xff}, limit+1)
	for _, tc := range []struct {
		name string
		size int
		want exchange
	}{
		{"empty", 0, exchange{read, "failure", "stdin_empty"}},
		{"one byte", 1, exchange{read, "success", data[:1]}},
		{"10 MiB", limit, exchange{read, "success", data[:limit]}},
		{"over limit", limit + 1, exchange{read, "failure", "stdin_too_large"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runCLI(t, bin, upload, bytes.NewReader(data[:tc.size]), tc.want, denied)
		})
	}

	t.Run("read error", func(t *testing.T) {
		dir, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		runCLI(t, bin, upload, dir, exchange{read, "failure", "stdin_read_failed"}, denied)
	})

	blocked := []exchange{denied, line, password}
	for _, tc := range []struct {
		command string
		steps   []exchange
	}{
		{upload, nil},
		{upload + " --prepare", []exchange{line, password}},
		{"pax import --draft-id 42", blocked},
		{"pax import-resume --account-id 12 --event-id 34 --draft-id 56 --sheet 2 --prepare", blocked},
		{"pax import-status --account-id 12 --event-id 34 --import-id 78", blocked},
	} {
		t.Run("untouched/"+tc.command, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			const input = "first\nsecond\n"
			if _, err := w.WriteString(input); err != nil {
				t.Fatal(err)
			}
			w.Close()
			runCLI(t, bin, tc.command, r, tc.steps...)
			if left, err := io.ReadAll(r); err != nil || string(left) != input {
				t.Fatalf("stdin after exit: %d/%d bytes left, err=%v", len(left), len(input), err)
			}
		})
	}

	t.Run("ordinary prompts", func(t *testing.T) {
		runCLI(t, bin, "login", strings.NewReader("one\ntwo\n"), denied,
			exchange{stdin("read_line"), "success", "one\n"},
			exchange{stdin("read_line"), "success", "two\n"})
	})
}

func runCLI(t *testing.T, bin, command string, input io.Reader, steps ...exchange) {
	t.Helper()
	connected := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		connected <- conn
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := strings.Fields(command)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"HOME=" + t.TempDir(), "MICEPAD_URL=ws" + strings.TrimPrefix(server.URL, "http")}
	cmd.Stdin = input
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()

	var peer Client
	select {
	case peer.conn = <-connected:
		defer peer.conn.Close()
	case err := <-done:
		t.Fatalf("CLI exited before connection: %v", err)
	}
	init, err := peer.readMsg()
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := make([]any, len(args))
	for i, arg := range args {
		wantArgs[i] = arg
	}
	program := init["program"].(map[string]any)
	if init["event"] != "initialization" ||
		!reflect.DeepEqual(init["protocol"], map[string]any{"version": "0.4.0"}) ||
		!reflect.DeepEqual(program["arguments"], wantArgs) {
		t.Fatalf("unexpected initialization: %v", init)
	}

	for _, step := range steps {
		if err := peer.writeMsg(step.request); err != nil {
			t.Fatal(err)
		}
		got, err := peer.readMsg()
		if err != nil {
			t.Fatal(err)
		}
		want := Message{"event": "resource", "name": step.request["name"], "status": step.status, "response": step.response}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v (%T), want %s (%T) with exact response", step.request["command"], got["status"], got["response"], step.status, step.response)
		}
	}
	if err := peer.writeMsg(Message{"event": "exit", "status": 0}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || output.Len() != 0 {
		t.Fatalf("CLI exit: %v, unexpected output: %d bytes", err, output.Len())
	}
}
