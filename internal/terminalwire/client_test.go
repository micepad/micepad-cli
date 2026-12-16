package terminalwire

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vmihailenco/msgpack/v5"
)

type runResult struct {
	status int
	err    error
}

type peer struct {
	t       *testing.T
	conn    *websocket.Conn
	storage string
	done    <-chan runResult
}

func startClient(t *testing.T, args ...string) (peer, Message) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	connected := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		connected <- conn
	}))
	t.Cleanup(server.Close)
	authority := server.Listener.Addr().String()
	client, err := Connect("ws://"+authority+"/terminal", "micepad", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	conn := <-connected
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	done := make(chan runResult, 1)
	go func() {
		defer close(done)
		status, err := client.Run(args)
		done <- runResult{status, err}
	}()
	t.Cleanup(func() {
		conn.Close()
		<-done
	})
	p := peer{t, conn, filepath.Join(home, ".micepad", "authorities", authority, "storage"), done}
	return p, p.receive()
}

func (p peer) receive() Message {
	p.t.Helper()
	kind, data, err := p.conn.ReadMessage()
	if err != nil {
		p.t.Fatal(err)
	}
	if kind != websocket.BinaryMessage {
		p.t.Fatalf("expected binary frame, got %d", kind)
	}
	var msg Message
	if err := msgpack.Unmarshal(data, &msg); err != nil {
		p.t.Fatal(err)
	}
	return msg
}

func (p peer) request(name, command string, params Message, status string, response any) {
	p.t.Helper()
	p.expect(Message{
		"event": "resource", "name": name, "action": "command",
		"command": command, "parameters": params,
	}, Message{"event": "resource", "name": name, "status": status, "response": response})
}

func (p peer) send(req Message) {
	p.t.Helper()
	data, err := msgpack.Marshal(req)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		p.t.Fatal(err)
	}
}

func (p peer) expect(req, want Message) {
	p.t.Helper()
	p.send(req)
	if got := p.receive(); !reflect.DeepEqual(got, want) {
		p.t.Fatalf("%s.%s: got %#v, want %#v", req["name"], req["command"], got, want)
	}
}

func exitResult(t *testing.T, status any) runResult {
	t.Helper()
	p, _ := startClient(t)
	p.send(Message{"event": "exit", "status": status})
	select {
	case got := <-p.done:
		return got
	case <-time.After(5 * time.Second):
		t.Fatalf("exit %T(%v) did not end the command", status, status)
		return runResult{}
	}
}

func TestExitStatus(t *testing.T) {
	for _, test := range []struct {
		status any
		want   int
	}{
		{1, 1}, {int8(1), 1}, {int16(1), 1}, {int32(1), 1}, {int64(1), 1},
		{uint8(1), 1}, {uint16(1), 1}, {uint32(1), 1}, {uint64(1), 1},
		{0, 0}, {uint16(255), 255},
	} {
		if got := exitResult(t, test.status); got.err != nil || got.status != test.want {
			t.Fatalf("exit %T(%v): got %d, %v; want %d", test.status, test.status, got.status, got.err, test.want)
		}
	}
}

func TestInvalidExitStatus(t *testing.T) {
	for _, status := range []any{nil, "0", false, 0.0, -1, int16(256), ^uint64(0)} {
		if got := exitResult(t, status); got.err == nil {
			t.Fatalf("exit %T(%v): got %d, want error", status, status, got.status)
		}
	}
}

func TestDownload(t *testing.T) {
	for _, test := range []struct {
		name              string
		first, next       any
		written, appended []byte
	}{
		{"binary", []byte{0x50, 0x4b, 0x00, 0xff, 0x80}, []byte{0xfe, 0x00},
			[]byte("PK\x00\xff\x80"), []byte("PK\x00\xff\x80\xfe\x00")},
		{"text", "café\r\n", "雪\n",
			[]byte("caf\xc3\xa9\r\n"), []byte("caf\xc3\xa9\r\n\xe9\x9b\xaa\n")},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, _ := startClient(t, "pax", "export")
			path := filepath.Join(p.storage, "exports", test.name)
			check := func(command string, content any, want []byte) {
				t.Helper()
				p.request("file", command, Message{"path": path, "content": content}, "success", nil)
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("%s: got %x, %v; want %x", command, got, err, want)
				}
			}
			check("write", test.first, test.written)
			check("append", test.next, test.appended)
			check("write", "", []byte{})
		})
	}
}

func TestInvalidDownloadDoesNotTouchFile(t *testing.T) {
	p, _ := startClient(t, "pax", "export")
	path := filepath.Join(p.storage, "example")
	p.request("file", "write", Message{"path": path, "content": "keep"}, "success", nil)
	for _, command := range []string{"write", "append"} {
		for _, invalid := range []any{nil, 42, Message{}} {
			p.request("file", command, Message{"path": path, "content": invalid}, "failure", "file content must be text or binary")
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "keep" {
		t.Fatalf("got %q, %v; want original file", got, err)
	}
}

func TestChangeMode(t *testing.T) {
	p, _ := startClient(t, "pax", "export")
	path := filepath.Join(p.storage, "example")
	p.request("file", "write", Message{"path": path, "content": "keep"}, "success", nil)
	check := func(want os.FileMode) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("mode = %04o, want %04o", got, want)
		}
	}
	for _, test := range []struct {
		mode any
		want os.FileMode
	}{
		{0, 0}, {uint16(0644), 0644}, {int32(0777), 0777}, {int64(0644), 0644},
	} {
		p.request("file", "change_mode", Message{"path": path, "mode": test.mode}, "success", nil)
		check(test.want)
	}
	for _, mode := range []any{nil, "0644", 420.0, -1, 01000, ^uint64(0)} {
		p.request("file", "change_mode", Message{"path": path, "mode": mode}, "failure", "mode must be an integer from 0000 to 0777 (octal)")
		check(0644)
	}
}

func TestInitialization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.csv")
	if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	p, init := startClient(t, "pax", "list", "--search", path, "sample.csv", "~/sample.csv", "")
	wantProgram := map[string]any{
		"name": "micepad", "version": "1.2.3",
		"arguments": []any{"pax", "list", "--search", path, "sample.csv", "~/sample.csv", ""},
	}
	if init["event"] != "initialization" || !reflect.DeepEqual(init["protocol"], map[string]any{"version": "0.4.0"}) ||
		!reflect.DeepEqual(init["program"], wantProgram) {
		t.Fatalf("unexpected initialization: %#v", init)
	}
	if _, err := os.Stat(p.storage); !os.IsNotExist(err) {
		t.Fatalf("unexpected storage after initialization: %v", err)
	}
}

func TestEmptyArguments(t *testing.T) {
	_, init := startClient(t)
	if got := init["program"].(map[string]any)["arguments"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("expected empty array, got %#v", got)
	}
}

func TestSessionLoad(t *testing.T) {
	p, _ := startClient(t, "whoami")
	path := filepath.Join(p.storage, "session.jwt")
	const saved = " opaque\r\nstate\n"

	p.request("session", "load", Message{}, "failure", "session unavailable")
	p.request("file", "write", Message{"path": path, "content": saved}, "success", nil)
	p.request("file", "exist", Message{"path": path}, "success", true)
	p.request("file", "read", Message{"path": path}, "failure", "file reads are not supported")
	p.request("file", "read", Message{}, "failure", "file reads are not supported")
	p.request("session", "read", Message{}, "failure", "session unavailable")
	p.request("session", "load", Message{"path": path}, "failure", "session unavailable")
	p.request("session", "load", nil, "failure", "session unavailable")
	req := Message{"event": "resource", "name": "session", "command": "load", "parameters": Message{}}
	want := Message{"event": "resource", "name": "session", "status": "failure", "response": "session unavailable"}
	p.expect(req, want)
	req["action"] = "other"
	p.expect(req, want)
	p.request("session", "load", Message{}, "success", saved)
	p.request("file", "delete", Message{"path": path}, "success", nil)
	p.request("session", "load", Message{}, "failure", "session unavailable")
}
