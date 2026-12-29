package terminalwire

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"

	"github.com/gorilla/websocket"
	"github.com/vmihailenco/msgpack/v5"
)

const ProtocolVersion = "0.4.0"

// Message is the wire format for Terminalwire protocol (MessagePack-encoded maps).
type Message map[string]interface{}

// MessagePack preserves integer widths. Check the range before narrowing to int.
func wireInt(value any, max int) (int, bool) {
	v := reflect.ValueOf(value)
	if v.CanInt() && v.Int() >= 0 && v.Int() <= int64(max) {
		return int(v.Int()), true
	}
	if v.CanUint() && v.Uint() <= uint64(max) {
		return int(v.Uint()), true
	}
	return 0, false
}

// Client implements the Terminalwire client protocol over WebSocket.
type Client struct {
	conn           *websocket.Conn
	authority      string
	storagePath    string
	programName    string
	programVersion string
	stdinReader    *bufio.Reader
	stdinMode      stdinMode
}

// Connect establishes a WebSocket connection to a Terminalwire server.
func Connect(wsURL, programName, programVersion string) (*Client, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}

	authority := u.Host
	homeDir, _ := os.UserHomeDir()
	storagePath := filepath.Join(homeDir, ".micepad", "authorities", authority, "storage")

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("websocket connect: %w", err)
	}

	return &Client{
		conn:           conn,
		authority:      authority,
		storagePath:    storagePath,
		programName:    programName,
		programVersion: programVersion,
		stdinReader:    bufio.NewReader(os.Stdin),
	}, nil
}

// Run sends the initialization message and returns the server's exit status.
func (c *Client) Run(args []string) (int, error) {
	defer c.conn.Close()
	c.stdinMode = stdinFor(args)

	if err := c.sendInit(args); err != nil {
		return 0, fmt.Errorf("init: %w", err)
	}

	for {
		msg, err := c.readMsg()
		if err != nil {
			return 0, fmt.Errorf("read: %w", err)
		}

		event, _ := msg["event"].(string)
		switch event {
		case "resource":
			err = c.handleResource(msg)
		case "exit":
			status, ok := wireInt(msg["status"], 255)
			if !ok {
				return 0, fmt.Errorf("exit status must be an integer from 0 to 255")
			}
			return status, nil
		default:
			err = fmt.Errorf("unknown event: %s", event)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "handle error: %v\n", err)
		}
	}
}

func (c *Client) sendInit(args []string) error {
	if args == nil {
		args = []string{}
	}
	storagePattern := filepath.Join(c.storagePath, "**/*")

	return c.writeMsg(Message{
		"event": "initialization",
		"protocol": map[string]interface{}{
			"version": ProtocolVersion,
		},
		"entitlement": map[string]interface{}{
			"authority":             c.authority,
			"schemes":               []interface{}{"http", "https"},
			"paths":                 []interface{}{c.storagePath, storagePattern},
			"environment_variables": []interface{}{"TERMINALWIRE_HOME"},
		},
		"program": map[string]interface{}{
			"name":      c.programName,
			"version":   c.programVersion,
			"arguments": args,
		},
	})
}

func (c *Client) writeMsg(msg Message) error {
	data, err := msgpack.Marshal(msg)
	if err != nil {
		return fmt.Errorf("msgpack encode: %w", err)
	}
	return c.conn.WriteMessage(websocket.BinaryMessage, data)
}

func (c *Client) readMsg() (Message, error) {
	_, data, err := c.conn.ReadMessage()
	if err != nil {
		return nil, fmt.Errorf("websocket read: %w", err)
	}

	var msg Message
	if err := msgpack.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("msgpack decode: %w", err)
	}
	return msg, nil
}

func (c *Client) succeed(name string, response interface{}) error {
	return c.writeMsg(Message{
		"event":    "resource",
		"name":     name,
		"status":   "success",
		"response": response,
	})
}

func (c *Client) fail(name string, reason string) error {
	return c.writeMsg(Message{
		"event":    "resource",
		"name":     name,
		"status":   "failure",
		"response": reason,
	})
}
