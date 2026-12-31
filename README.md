# Micepad CLI

A [Terminalwire](https://terminalwire.com) client for [Micepad](https://micepad.co). The CLI manages server selection locally. Event commands and their help run on the selected server over WebSocket.

## Install and update

Run this in **Bash**. The parentheses keep `installer` local to the subshell. The script runs only after a successful, nonblank download.

```bash
(
  installer=$(curl -fsSL https://github.com/micepad/micepad-cli/releases/latest/download/install.sh) &&
    [[ $installer =~ [^[:space:]] ]] && bash <<< "$installer"
)
```

The installer verifies the binary checksum and sets up your PATH (macOS/Linux, amd64/arm64). Run `micepad update` to check for and install updates. `micepad --version` (`-v`) prints the build; `micepad version` also shows the effective target and local paths. Neither checks for updates.

Use `micepad update --help` (or `-h`) for local usage without running the updater. The same flags work for `configure`, `env`, and `version`. `micepad help` still asks the selected server.

## Choose a server

```bash
micepad env                     # List configured URLs; ★ marks the saved default
micepad -e dev version          # Check a one-off target without connecting
```

A new installation starts on `prod` (`wss://studio.micepad.co/terminal`). `dev` and `alpha` are also seeded. Check the actual URLs with `micepad env`: any name can be reconfigured.

For server commands and `version`, the first applicable setting wins:

1. `-e NAME`, `--env NAME`, `-e=NAME` or `--env=NAME`, anywhere before `--`. Repeated selectors must name the same environment.
2. A nonempty `MICEPAD_URL`, for example `MICEPAD_URL=ws://localhost:3000/terminal micepad version`.
3. The active environment in `~/.micepad/config.json`.

Names are exact. For example, if an environment is named `-e`, both `-e -e` and `-e=-e` select it. Unknown names and invalid WebSocket URLs fail instead of falling back to production. The CLI forwards `--` and literal arguments such as `groups show -- -e`. A selector with a value after `--` is rejected to avoid silently changing servers.

Use `micepad configure --url URL` to replace the active environment’s saved URL. Pass the URL directly after `--url`; `configure` no longer reads stdin. To repair another environment without switching, run `micepad -e dev configure --url ws://localhost:3000/terminal`. The old URL can be invalid. `MICEPAD_URL` does not change which entry you edit.

To create a new environment, use `micepad env add NAME URL`. Switch to an existing environment with `micepad env use NAME` even if the saved selection is broken. `micepad env remove NAME` removes an inactive custom entry or restores an inactive built-in to its original URL.

## Discover server commands

Set the shell variable `TARGET` to a configured name and verify its URL before signing in. Use the same target throughout a workflow.

```bash
micepad -e "$TARGET" version
micepad -e "$TARGET" login       # Browser authorization
micepad -e "$TARGET" whoami
micepad -e "$TARGET" tree
micepad -e "$TARGET" events help
```

**Scoped commands** take explicit account and event IDs. Look them up on the target server and pass the required IDs on each call:

```bash
micepad -e "$TARGET" accounts list
micepad -e "$TARGET" events list --account-id 12
```

**Legacy servers** may instead use session context (`micepad -e "$TARGET" events list`, then `micepad -e "$TARGET" events use SLUG`). That selection does not replace explicit IDs on scoped commands. Follow `micepad -e "$TARGET" help` on your server.

## Import participants

On a server with scoped attendee imports enabled, redirect or pipe a nonempty CSV, XLS or XLSX file (up to 10 MiB). Use exactly one `--file -`, never a file path. The import commands do not prompt; only the upload reads stdin.

```bash
micepad -e "$TARGET" pax import --account-id 12 --event-id 34 --file - --prepare < attendees.xlsx
```

`--prepare` stops before submission. Inspect the JSON `state`, `warnings`, `error` and `pending`. A `draft` is not queued. Without `--prepare`, upload or resume can submit as soon as all decisions are resolved.

**Before submitting:** imports can update existing attendees. Blank mapped cells can clear optional fields, and matching by email while mapping a QR code can overwrite existing QR codes.

Resume with the returned `draft_id` and any requested `--sheet` or `--columns` decisions (1-based indexes). For example, to choose the second sheet and submit if ready:

```bash
micepad -e "$TARGET" pax import-resume --account-id 12 --event-id 34 --draft-id 56 --sheet 2
```

`queued` means accepted, not finished. Poll the returned `import_id` until `completed` or `failed`. If interrupted, check the same ID rather than uploading again.

```bash
micepad -e "$TARGET" pax import-status --account-id 12 --event-id 34 --import-id 78
```

Add `--errors-page 1` (then `2`, etc.) for redacted `row_errors`. The first data row is row 1. Earlier changes may remain after a failure.

Legacy template downloads (`micepad -e "$TARGET" pax import --template`, optionally `--format xlsx`) are separate from stdin imports and available only where the server offers them.

## AI coding tools

Install [Micepad Skills](https://github.com/micepad/skills) with `npx skills add micepad/skills -g`, then use `/micepad` or `/micepad-admin` in your AI coding tool.

## License

MIT
