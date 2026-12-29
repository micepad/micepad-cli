# Micepad CLI

Command-line interface for the [Micepad](https://micepad.co) event management platform. Manage events, participants, check-ins, campaigns, and more — right from your terminal.

## How It Works

Micepad CLI is a thin client powered by [Terminalwire](https://terminalwire.com). Event management commands run on the Micepad server over a WebSocket connection. Available features depend on the server and the capabilities of your CLI.

## Installation

```bash
curl -fsSL https://github.com/micepad/micepad-cli/releases/latest/download/install.sh | bash
```

This downloads the prebuilt binary for your platform (macOS/Linux, amd64/arm64), verifies checksums, and adds it to your PATH.

To update:

```bash
micepad update
```

## Quick Start

```bash
# Authenticate (opens browser for authorization)
micepad login

# List your events
micepad events list

# Select an event to work with
micepad events use my-event-slug

# Check who you are and what's selected
micepad whoami

# See all available commands
micepad tree
```

## Environments

The CLI ships with three built-in environments:

| Name | URL | Description |
|------|-----|-------------|
| `prod` (default) | `wss://studio.micepad.co/terminal` | Production |
| `alpha` | `wss://launchpad.micepad.co/terminal` | Alpha / staging |
| `dev` | `ws://localhost:3000/terminal` | Local development |

### Switching environments

```bash
# Default is prod — no flag needed
micepad events list

# Use -e flag for a one-off command (like kamal -d)
micepad -e alpha events list
micepad -e dev login

# Switch the default environment
micepad env use alpha
micepad env use prod
```

### Managing environments

```bash
# List all environments (★ marks active)
micepad env

# Add a custom environment
micepad env add staging wss://staging.example.com/terminal

# Remove an environment
micepad env remove staging
```

### Environment variable override

`MICEPAD_URL` overrides the active environment. An explicit `-e NAME` or `--env NAME` takes precedence over `MICEPAD_URL`. Use a configured name: unknown names fall back to production.

```bash
MICEPAD_URL="ws://localhost:3000/terminal" micepad login
```

Config is stored at `~/.micepad/config.json`.

## Commands

### Authentication

| Command | Description |
|---------|-------------|
| `micepad login` | Authenticate via browser-based authorization |
| `micepad logout` | Clear session |
| `micepad whoami` | Show current user, account, and event |

### Events

| Command | Description |
|---------|-------------|
| `micepad events list` | List all events in your account |
| `micepad events create` | Create a new event |
| `micepad events use SLUG` | Set the active event context |
| `micepad events current` | Show details of the active event |
| `micepad events stats` | Show event dashboard statistics |

### Participants

| Command | Description |
|---------|-------------|
| `micepad pax list` | List participants (with filters) |
| `micepad pax show ID` | Show participant details |
| `micepad pax add` | Add a new participant |
| `micepad pax update ID` | Update a participant |
| `micepad pax checkin ID` | Check in a participant |
| `micepad pax checkout ID` | Check out a participant |
| `micepad pax count` | Count participants by status |
| `micepad pax export` | Export participants to CSV/XLSX |
| `micepad -e alpha pax import --account-id A --event-id E --file -` | [Import participants on Launchpad](#importing-participants) |

#### Filtering participants

```bash
# Filter by RSVP status
micepad pax list --status confirmed

# Filter by check-in status
micepad pax list --checkin checked_in

# Filter by group
micepad pax list --group "VIP"

# Search by name or email
micepad pax list --search "john"

# Combine filters
micepad pax list --status confirmed --checkin not_checked_in --limit 100
```

#### Importing participants

Use a CLI that supports stdin uploads and a Launchpad server with attendee imports enabled. Confirm `alpha` points to Launchpad, then sign in with `micepad -e alpha login`. Look up the account and event IDs and pass both on every import command.

```bash
micepad -e alpha accounts list
micepad -e alpha events list --account-id 12
```

Pipe or redirect a nonempty CSV, XLS or XLSX file (up to 10 MiB). Use exactly one `--file -`, never a path. Imports never prompt; only the upload reads stdin.

```bash
micepad -e alpha pax import --account-id 12 --event-id 34 --file - --prepare < attendees.xlsx
```

`--prepare` pauses before submission. Without it, upload and resume submit when all decisions are resolved. Check the JSON `state`, `warnings`, `error` and `pending`. A `draft` is not queued. Resume with its `draft_id` and any needed `--sheet` or `--columns` decisions (1-based indexes).

**Warning:** Imports can update existing attendees. Blank cells in mapped columns can clear existing values in optional fields. If you match by email, mapping a QR code column can overwrite existing QR codes.

```bash
# Example: choose the second sheet and submit if ready
micepad -e alpha pax import-resume --account-id 12 --event-id 34 --draft-id 56 --sheet 2
```

`queued` means accepted, not finished. Poll the returned `import_id` until `completed` or `failed`. If interrupted, check the same ID rather than uploading again.

```bash
micepad -e alpha pax import-status --account-id 12 --event-id 34 --import-id 78
```

Status omits `row_errors` by default. After processing, add `--errors-page 1` to list failed rows. Use `--errors-page 2` for the next page, and so on.

```bash
micepad -e alpha pax import-status --account-id 12 --event-id 34 --import-id 78 --errors-page 1
```

`row_errors` shows failure reasons with personal data redacted. Row numbers match Studio: the first data row is 1, regardless of its spreadsheet line number. If the import fails, earlier changes may remain.

**Legacy template downloads:** On servers that offer them, use `micepad pax import --template` (optionally with `--format xlsx`). This is separate from the Launchpad workflow.

### Groups

| Command | Description |
|---------|-------------|
| `micepad groups list` | List all groups |
| `micepad groups create` | Create a new group |
| `micepad groups show NAME` | Show group details with RSVP breakdown |

### Registration Types

| Command | Description |
|---------|-------------|
| `micepad regtypes list` | List registration types with capacity |
| `micepad regtypes create` | Create a registration type |

### Forms

| Command | Description |
|---------|-------------|
| `micepad forms list` | List forms |
| `micepad forms fields ID` | List all fields including hidden ones |
| `micepad forms add-field ID` | Add a field |
| `micepad forms update-field ID SLUG` | Update a field |
| `micepad forms reorder ID` | Reorder form fields |
| `micepad forms update ID` | Update form settings |
| `micepad forms publish ID` | Publish form (makes it live) |
| `micepad forms unpublish ID` | Close registration |
| `micepad forms url ID` | Get the public registration URL |

### Check-ins

| Command | Description |
|---------|-------------|
| `micepad checkins stats` | Show check-in statistics with velocity |
| `micepad checkins stats --watch` | Live-refresh stats every 2 seconds |
| `micepad checkins recent` | Show recent check-in activity |
| `micepad checkins add-staff` | Add check-in staff |
| `micepad checkins remove-staff EMAIL` | Remove staff member |
| `micepad checkins staff` | List check-in staff |
| `micepad checkins staff-activity` | Staff performance stats |

### Campaigns

| Command | Description |
|---------|-------------|
| `micepad campaigns list` | List campaigns |
| `micepad campaigns create` | Create a new campaign |
| `micepad campaigns show ID` | Show campaign details |
| `micepad campaigns update ID` | Update campaign settings |
| `micepad campaigns add-section ID` | Add a content section |
| `micepad campaigns sections ID` | List all sections |
| `micepad campaigns add-recipients ID` | Add recipients |
| `micepad campaigns send ID` | Send a campaign |
| `micepad campaigns cancel ID` | Cancel a scheduled campaign |
| `micepad campaigns stats ID` | Show delivery statistics |

### Badges

| Command | Description |
|---------|-------------|
| `micepad badges list` | List badge templates |
| `micepad badges create` | Create a badge template |
| `micepad badges show ID` | Show badge template with fields |
| `micepad badges add-field ID` | Add a field to badge template |

### QR Login Tokens (Kiosks)

| Command | Description |
|---------|-------------|
| `micepad qrlogin generate` | Create a kiosk access token |
| `micepad qrlogin list` | List active tokens |
| `micepad qrlogin revoke ID` | Revoke a token |

### Templates

| Command | Description |
|---------|-------------|
| `micepad templates list` | List all templates |

### Meta

| Command | Description |
|---------|-------------|
| `micepad tree` | Show full command tree |
| `micepad help` | Show top-level help |
| `micepad events help` | Show subcommand help |

## Participant Identifiers

Several commands accept a participant identifier. You can use any of:

- **Prefix ID**: `pax_abc123`
- **Email**: `john@example.com`
- **Code**: the participant's registration code
- **QR Code**: the participant's QR code value

```bash
micepad pax show pax_abc123
micepad pax show john@example.com
micepad pax checkin pax_abc123
```

## AI Coding Tools

Install [Micepad Skills](https://github.com/micepad/skills) to use the CLI from Claude Code, Cursor, VS Code (Copilot), Gemini CLI, and more:

```bash
npx skills add micepad/skills -g
```

Then use `/micepad` or `/micepad-admin` in your AI coding tool.

## License

MIT
