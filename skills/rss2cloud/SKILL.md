---
name: rss2cloud
description: Operate 115 cloud storage, offline downloads (magnet/RSS), batch rename, uploads, labels, stars, and download/play tickets safely through the rss2cloud CLI with unified JSON envelopes and structured exit codes.
---

# rss2cloud Agent Skill

Use `rss2cloud` as a stateless, machine-readable CLI for 115 cloud storage and offline tasks.

## 1. Hard Rules

1. **Always pass `--json`** (and `--config <path>` when targeting a non-default `config.toml`; add `--non-interactive` in automation). Parse stdout as a **single JSON envelope**:
   - Success: `{"ok": true, "command": "...", "data": {...}}`
   - Failure: `{"ok": false, "command": "...", "error": {"code": "...", "message": "...", "retryable": false, "retry_after_ms": 0, "details": {...}}}`
2. **Never use `rss2cloud fs shell`** for automation (it exits `2` with `NON_INTERACTIVE_UNSUPPORTED` in non-TTY mode).
3. **Never expose plaintext cookies**:
   - Do not read or print `.cookies` files or `auth.cookies` values into chat context.
   - Do not pass `--include-cookie` to `fs link` unless the user explicitly asks to export plaintext `Cookie` headers for an external player/downloader.
4. **Follow the safe workflow**: `Preflight -> Read-only inspect -> --dry-run preview -> Execute -> Verify`.
5. **Gate irreversible deletes**: `task clear --type done-and-delete|all-and-delete` and `task delete --delete-files` always require `--yes`. Never pass `--yes` to them without explicit user confirmation.
6. **Respect `truncated: true`**: Whenever list output (`fs.ls`, `fs.search`, `task.list`, `history`, `fs.star.list`, `fs.label.files`) reports `truncated: true`, narrow filters or raise `--limit` before claiming completeness.

## 2. Preflight (First Step)

Run before any write workflow:

```bash
rss2cloud doctor --check-auth --json
```

If using a specific config file:

```bash
rss2cloud --config <config.toml> doctor --check-auth --json
```

`doctor --check-auth` reports config source paths, SQLite writability, proxy, masked cookie metadata, and live 115 quota without leaking secrets.

## 3. Auth Recovery & Private Cookie-Importer Hook

When any command exits with code `3` (`AUTH_REQUIRED`, `AUTH_EXPIRED`, or `SESSION_KICKED`):

1. Check whether the user provides an optional local override file **`LOCAL.md`** in this skill directory (gitignored) or sets the environment variable **`RSS2CLOUD_COOKIE_CMD`**.
2. If present, run the exporter and importer **in a single shell pipe** so plaintext cookies never enter logs or model context:

   ```bash
   # POSIX / bash (RSS2CLOUD_COOKIE_CMD must come from trusted local config)
   sh -c "$RSS2CLOUD_COOKIE_CMD" | rss2cloud auth import --stdin --verify --json
   ```

   ```powershell
   # PowerShell (example when RSS2CLOUD_COOKIE_CMD or LOCAL.md supplies the command)
   Invoke-Expression $env:RSS2CLOUD_COOKIE_CMD | rss2cloud auth import --stdin --verify --json
   ```

3. If neither is configured, stop and ask the user to run `rss2cloud auth login` interactively in a terminal (or supply a one-shot cookie exporter command).
4. If `auth import` exits `2` with `CONFIG_ERROR` stating that `config.toml` has inline `auth.cookies`, ask the user to move credentials into `auth.cookies_file` so imported cookies actually take effect.

## 4. Exit Code Recovery Playbook (0–6)

| Exit Code | Error Codes | Action |
| --- | --- | --- |
| `0` | — | Parse `data` and continue. Check `truncated` on list responses. |
| `1` | `PROVIDER_FAILURE`, `NETWORK_ERROR`, `INTERNAL_ERROR` | Check `error.details.partial` to avoid duplicating applied work. Retry at most once or report error. |
| `2` | `INVALID_ARGS`, `INVALID_PATH`, `INVALID_NAME`, `CONFIG_ERROR`, `CONFIRMATION_REQUIRED`, `NON_INTERACTIVE_UNSUPPORTED`, `UPLOAD_EMPTY`, `UPLOAD_TOO_LARGE` | Fix arguments/config, or ask user confirmation before adding `--yes`. Do not retry blindly. |
| `3` | `AUTH_REQUIRED`, `AUTH_EXPIRED`, `SESSION_KICKED` | Follow Section 3 (Auth Recovery). Halt remaining 115 calls until auth succeeds. |
| `4` | `NOT_FOUND`, `NOT_DIRECTORY`, `ALREADY_EXISTS`, `AMBIGUOUS_PATH`, `MOVE_CONFLICT` | Inspect `error.details.conflicts` (`file_file`, `dir_dir`, `file_dir`, `dir_file`). Re-check with `fs ls` / `fs stat`. |
| `5` | `RATE_LIMITED`, `WAF_TIMEOUT` (`retryable: true`) | Sleep at least `error.retry_after_ms` milliseconds, then retry with bounded attempts. |
| `6` | `SECURITY_VERIFICATION_REQUIRED` (`retryable: false`) | **Circuit break immediately.** Stop all further 115 calls. Never retry. Show `error.details.hint` (and `error.details.verify_url` if present) and ask the user to verify manually. |

Whenever a batch command (`fs mv`, `fs rm`, `fs flatten`, `fs search-mv`, `rss run`, `magnet`, `fs star add/remove`) fails mid-way, read `error.details.partial` before deciding how to resume.

## 5. Command Quick Reference

All commands accept global flags: `--json`, `--config <path>`, `--non-interactive`, `--quiet`, `--no-cache`.

- **Health & Auth**:
  - `doctor [--check-auth]`
  - `quota`
  - `auth status` | `auth login` (interactive only) | `auth import --stdin [--verify]`
  - `config show` (masked secrets)
- **RSS**:
  - `rss list [--site <host>]`
  - `rss preview [url | --name <name> | --all]` (read-only, no 115 auth required)
  - `rss run [url | --name <name> | --all] [--dry-run]`
- **Offline & History**:
  - `magnet [link...] [-l <link>] [--text <file>] [--stdin] [--cid <id> | --dir <cloud-path>] [--savepath <name>] [--dry-run]`
  - `task list [-n <N>] [-s all|done|failed|running] [--full-name]` (`rss2cloud task` is an alias)
  - `task delete <hash...> [--delete-files --yes]` (always requires `--yes` with `--delete-files`)
  - `task clear --type <done|all|failed|running|done-and-delete|all-and-delete> [--dry-run] [--yes]` (`done-and-delete` / `all-and-delete` always require `--yes`)
  - `history [--limit <N>] [--name <feed>] [--query <keyword>] [--full-name]`
- **Cloud Filesystem (`fs`)**:
  - `fs pwd` | `fs stat <path>` | `fs ls [path] [--dirs-only|--files-only] [--sort name|size] [--limit <N>]`
  - `fs search <root> <keyword> [--type all|doc|image|audio|video|archive|app|book|0-7] [--ext <ext>] [--include-dirs] [--limit <N>]` (`--type` and `--ext` are mutually exclusive)
  - `fs mkdir [-p|--parents] <path...>` (JSON: single path -> Entry object; multiple paths -> `{count, entries}`)
  - `fs rename <path> <new-name>`
  - `fs batch-rename (--map <file> | --stdin) [--dry-run] [--save-rollback <file>]`
  - `fs mv <src...> <dst-dir> [--dry-run]`
  - `fs cp <src...> <dst-dir>`
  - `fs rm <path...> [--dry-run]` (moves to 115 recycle bin)
  - `fs search-mv <root> <keyword> <dst-dir> [--type ... | --ext ...] [--dry-run]`
  - `fs flatten <dir> [--dry-run] [--keep-empty-dirs]`
  - `fs star <add|remove> <path...>` | `fs star list [--limit <N>]`
  - `fs label list` | `create <name> [--color blank|red|orange|yellow|green|blue|purple|gray]` | `delete <id-or-name>` | `tag <path> [label... | --clear]` | `files <id-or-name> [--limit <N>]`
  - `fs link <path> [--kind download|video|image] [--include-cookie]`
  - `fs upload <local-path> --to <cloud-dir> [--name <remote-name>]` (max 5 GiB)

## 6. High-Frequency Task Recipes

### A. Tune & Run an RSS Subscription
1. `rss2cloud rss list --json`
2. `rss2cloud rss preview --name <feed> --json` (inspect `fetched`, `filtered`, `skipped_cached`, `items`)
3. `rss2cloud rss run --name <feed> --dry-run --json`
4. `rss2cloud rss run --name <feed> --json`

### B. Submit Magnet Links by Cloud Directory
1. `rss2cloud fs ls /anime --dirs-only --json`
2. `rss2cloud magnet --stdin --dir /anime/show --dry-run --json`
3. Remove `--dry-run` to submit, then verify with `rss2cloud task list -n 10 --json`.

### C. Safe Batch Rename with Rollback
1. `rss2cloud fs search /anime "keyword" --type video --json`
2. Prefer passing `path` entries in the same directory so directory cache is reused and cycle/collision checks catch swaps (`a -> b, b -> a`).
3. Dry-run first:
   `rss2cloud fs batch-rename --map rename.json --dry-run --json`
4. Apply with rollback map:
   `rss2cloud fs batch-rename --map rename.json --save-rollback rollback.json --json`
5. To revert, pass the saved rollback map:
   `rss2cloud fs batch-rename --map rollback.json --json`

### D. Flatten or Search-Move Organization
1. Always preview first:
   - `rss2cloud fs flatten /anime/pack --dry-run --json`
   - `rss2cloud fs search-mv /inbox "Show" /anime/show --type video --dry-run --json`
2. Inspect `planned_moves`, `planned_removals`, `skipped`, and `conflicts`.
3. Re-run without `--dry-run` only when `conflicts` is empty.

### E. Star, Label, and Upload (<=5 GiB)
- `rss2cloud fs mkdir -p /anime/2026/show --json`
- `rss2cloud fs upload ./episode01.mkv --to /anime/2026/show --json`
- `rss2cloud fs label create watching --color blue --json`
- `rss2cloud fs label tag /anime/2026/show/episode01.mkv watching --json`
- `rss2cloud fs star add /anime/2026/show/episode01.mkv --json`

### F. Get Download / Play Ticket Safely
- `rss2cloud fs link /anime/show/ep01.mkv --kind download --json`
- Defaults mask the `Cookie` header and return `requires_cookie: true, cookie_included: false`. Only pass `--include-cookie` after explicit user consent.
