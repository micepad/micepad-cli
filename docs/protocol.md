# Micepad wire contract: 0.4.0

Any client can implement this contract. `protocol.version` must be the string `"0.4.0"`. Compatibility doesn't depend on the client binary, `program.name` or release metadata in `program.version`. Upgrade both peers for this breaking change. If the server requests an upgrade, display its message, honor the exit status and update the implementation; don't retry with an older protocol or just change a release number.

## One command per WebSocket

Send one MessagePack map per binary WebSocket message. The client opens the configured endpoint and sends this initialization first (illustrative map notation):

```text
{event: "initialization",
 protocol: {version: "0.4.0"},
 program: {name: "<client>", version: "<release>", arguments: []},
 entitlement: {authority: "<host[:port]>", schemes: ["http", "https"],
               paths: ["<storage>", "<storage>/**/*"],
               environment_variables: ["TERMINALWIRE_HOME"]}}
```

Use the endpoint's actual authority and its own storage root. The Go CLI uses `~/.micepad/authorities/<authority>/storage` and advertises absolute paths. Send the remaining command arguments as an array of strings after local environment selection, including `[]` for no arguments. Never probe, copy or rewrite path-like arguments.

The server drives resources. Reply to each request with the same resource name, not the command:

```text
server → client  {event: "resource", name: "<name>", action: "command", command: "<command>", parameters: {...}}
client → server  {event: "resource", name: "<name>", status: "success", response: <value or nil>}
             or  {event: "resource", name: "<name>", status: "failure", response: "<reason>"}
server → client  {event: "exit", status: <integer>}
```

Accept any signed or unsigned MessagePack integer width for exit statuses and file modes. Exit ends the command without a reply. A valid exit status is 0–255; a missing or invalid status must fail the command.

For resource success, return `nil` unless a value is indicated:

- `stdout` / `stderr`: `print` or `print_line` with string `data`. `stdin`: `read_line` returns a string including the newline; `read_password` returns hidden input without the newline.
- `browser`: open an HTTP(S) `url`. `environment_variable.read` returns the string for an allowed `name`.
- `directory`: `create`, `delete`, `exist` (boolean), `list` (glob matches or nil). `file`: `exist` (boolean), `delete`, `change_mode` with integer `mode` (permission bits `0000`–`0777` octal; reject invalid modes without changing the file), `write` and `append`. These operations use a storage `path`; the Go CLI resolves relative paths from `~/.micepad/`.
- Downloads go **server → client only**: preserve `content` as MessagePack text (`str`) or binary (`bin`) bytes, without conversion to base64. Reject other content types. There is no upload, staging or general-purpose file read. Answer `file.read` with failure, even for files in storage.

## Saved context

The server creates storage and uses the existing `file.exist`, `file.write` and `file.delete` commands for session state. To restore it, the only request is:

```text
{event: "resource", name: "session", action: "command", command: "load", parameters: {}}
```

Return `name: "session"`, `status: "success"` and the raw opaque string from the connected authority's fixed `<storage>/session.jwt` as `response`. Do not parse, trim or log it. Require the empty map: no path or other parameters. Missing, unreadable or unsupported state and unsupported session requests return `status: "failure"` with a generic string. Never fall back to `file.read`.

Reference: [initialization and envelopes](../internal/terminalwire/client.go), [resource handlers](../internal/terminalwire/resources.go), [contract tests](../internal/terminalwire/client_test.go).
