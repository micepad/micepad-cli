# Security Report: Micepad CLI (Go Rewrite)

**Date:** 2026-03-26
**Scope:** Terminalwire protocol client — file access, environment variables, browser, stdin/stdout

## Architecture

The CLI is a thin client. The server drives interactions over WebSocket using Terminalwire. In protocol `0.4.0`, files are download-only. The CLI forwards arguments without local path checks, copying or rewriting. It rejects `file.read` with a failure response even inside storage.

```
Server ──[WebSocket]──▶ CLI Client ──▶ Local filesystem, env vars, browser
```

The only saved contents returned to the server are its own opaque session. The [wire contract](protocol.md#saved-context) requires a pathless `session.load`; failures disclose neither local paths nor state.

## Threat Model

| Direction | Risk Level | Description |
|-----------|------------|-------------|
| Server → Client | **Critical** | Trust the configured server: it can load its saved session, write downloads, prompt for input and open web URLs |
| Client → Server | Low | Rails must validate command arguments and prompt responses |

## Vulnerabilities Found & Fixed

### 1. Arbitrary File Read/Write (Critical)

**Before:** `handleFile` and `handleDirectory` accepted any path from the server with no validation. A compromised server could read `~/.ssh/id_ed25519`, `~/.aws/credentials`, `/etc/passwd`, or write to `~/.zshrc`.

**Attack vectors:**
- Absolute paths: `{command:"read", path:"/etc/passwd"}`
- Tilde expansion: `{command:"read", path:"~/.ssh/id_ed25519"}`
- Path traversal: `{command:"read", path:"authorities/../../.ssh/id_ed25519"}`

**Verified:** All three vectors successfully read files in testing.

**Fix:** Added `isAllowedPath()` check — all file and directory operations must resolve within `~/.micepad/authorities/<authority>/storage/`. Uses `filepath.Clean()` to neutralize `..` traversal before prefix comparison.

**Files:** `internal/terminalwire/resources.go` — `isAllowedPath()`, enforced in `handleFile()` and `handleDirectory()`

### 2. Environment Variable Leak (High)

**Before:** `handleEnvVar` read any environment variable the server requested — `AWS_SECRET_ACCESS_KEY`, `GITHUB_TOKEN`, `DATABASE_URL`, etc.

**Fix:** Allowlist restricted to `TERMINALWIRE_HOME` and `MICEPAD_HOME`. All other requests return "access denied."

**File:** `internal/terminalwire/resources.go` — `allowedEnvVars` map

### 3. Browser Scheme Abuse (Medium)

**Before:** `handleBrowser` opened any URL — including `file:///`, `javascript:`, or phishing URLs.

**Fix:** Only `http://` and `https://` schemes are allowed.

**File:** `internal/terminalwire/resources.go` — `handleBrowser()`

### 4. Relative Path Resolution (Medium)

**Before:** `expandPath()` only handled `~/` prefix. The server sends relative paths (e.g., `authorities/.../storage/file.csv`), which resolved against CWD instead of `~/.micepad/`. This broke file operations and could expose files in the working directory.

**Fix:** Non-absolute paths now resolve against `~/.micepad/` (the Terminalwire home directory).

**File:** `internal/terminalwire/resources.go` — `expandPath()`

### 5. Session Size Limit (Denial of Service)

The session loader checks for a regular file of at most 10 MiB before reading. There is no general file read or upload operation.

**File:** `internal/terminalwire/resources.go` — `loadSession()`

### 6. Stdin Buffer Loss (Bug, not security)

**Before:** `handleStdin` created a new `bufio.NewReader(os.Stdin)` on every `read_line` call, discarding buffered data. This broke piped answers to consecutive prompts.

**Fix:** Single `bufio.Reader` stored on the `Client` struct, reused across all stdin reads.

**Files:** `client.go`, `resources.go`

## Security Model After Fixes

```
Server request
     │
     ▼
┌─────────────────────────────┐
│ Resource type?              │
├─────────────────────────────┤
│ session                     │
│  → load, parameters: {}     │──▶ fixed session.jwt only
├─────────────────────────────┤
│ file.read                   │──▶ failure
│ other file/directory        │
│  → isAllowedPath()?         │──▶ NO  → "access denied"
├─────────────────────────────┤
│ environment_variable        │
│  → in allowlist?            │──▶ NO  → "access denied"
├─────────────────────────────┤
│ browser                     │
│  → http/https scheme?       │──▶ NO  → "access denied"
├─────────────────────────────┤
│ stdout/stderr/stdin         │
│  → always allowed (I/O)     │
└─────────────────────────────┘
```

## Remaining Considerations

| Area | Status | Notes |
|------|--------|-------|
| TLS enforcement | Mitigated | `wss://` used by default; `MICEPAD_URL` override could use `ws://` for local dev |
| WebSocket origin validation | Server-side | Ensure server validates WebSocket origin headers |
| Rate limiting | Server-side | Protect against rapid reconnect or request flooding |
| Session storage | Local | Protect the per-authority storage directory and its `session.jwt` file |
| `MICEPAD_URL` spoofing | User responsibility | A malicious URL connects to a rogue server; user must trust the URL they set |

## Recommendations

1. **Consider `ws://` warning:** Print a warning when `MICEPAD_URL` uses `ws://` (unencrypted) outside of `localhost`.
2. **Pin server certificate:** For production use, consider certificate pinning to prevent MITM even with valid TLS.
3. **Audit log:** Log all file access operations client-side for forensic review.
