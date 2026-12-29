---
name: rss2cloud
description: Operate 115 cloud storage, offline downloads (magnet/RSS), batch move/copy/delete/rename, uploads, and download/play tickets safely through the rss2cloud CLI with unified JSON envelopes and structured exit codes.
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
5. **Prefer `id:<fid>` for follow-up mutations**: After `fs ls --json` or `fs search --json` returns entry IDs, pass `id:<fid>` directly to `fs rm`, `fs mv`, `fs cp`, `fs rename`, `fs stat`, `fs link`, or `magnet --dir` to skip repeated directory traversals.
6. **Gate irreversible deletes**: `task clear --type done-and-delete|all-and-delete` and `task delete --delete-files` always require `--yes`. Never pass `--yes` to them without explicit user confirmation.
7. **Respect `truncated: true`**: Whenever list output (`fs.ls`, `fs.search`, `task.list`, `history`) reports `truncated: true`, narrow filters or raise `--limit` before claiming completeness.

## 2. Preflight (First Step)

Run before any write workflow:

```bash
rss2cloud status --json
```

Useful variants:
- Specific config: `rss2cloud --config <config.toml> status --json`
- Local-only (no 115 API call): `rss2cloud status --local --json`
- Include masked effective config: `rss2cloud status --show-config --json`

`status` reports config source paths, SQLite writability, proxy, masked cookie metadata, live 115 auth state, and storage quota without leaking secrets.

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

Whenever a batch command (`fs mv`, `fs cp`, `fs rm`, `rss run`, `magnet`) fails mid-way, read `error.details.partial` before deciding how to resume.

## 5. Command Quick Reference

All commands accept global flags: `--json`, `--config <path>`, `--non-interactive`, `--quiet`, `--no-cache`.
`fs` also accepts `--cwd <dir>`, `--root-id <id>`, and `--cache-ttl <duration>` (default `30s` across memory and SQLite; `0` or `--no-cache` disables). To bypass only directory listing cache without bypassing the 24h cached 115 app version, prefer `--cache-ttl 0` over global `--no-cache`.
All `fs` targets (and `magnet --dir`) accept either cloud paths or `id:<fid>` (e.g. `id:123456`).

- **Status & Auth**:
  - `status [--local] [--show-config]`
  - `auth login` (interactive only) | `auth import --stdin [--verify]`
- **RSS**:
  - `rss list [--site <host>]`
  - `rss run [url | --name <name> | --all] [--dry-run]` (`--dry-run` is read-only and requires no 115 auth)
- **Offline & History**:
  - `magnet [link...] [-l <link>] [--text <file>] [--stdin] [--cid <id> | --dir <cloud-path|id:fid>] [--savepath <name>] [--dry-run]`
  - `task list [-n <N>] [-s all|done|failed|running] [--full-name]` (`rss2cloud task` is an alias)
  - `task delete <hash...> [--delete-files --yes]` (always requires `--yes` with `--delete-files`)
  - `task clear --type <done|all|failed|running|done-and-delete|all-and-delete> [--dry-run] [--yes]` (`done-and-delete` / `all-and-delete` always require `--yes`)
  - `history [--limit <N>] [--name <feed>] [--query <keyword>] [--full-name]`
- **Cloud Filesystem (`fs`)**:
  - `fs stat <target>` | `fs ls [target] [--dirs-only|--files-only] [--sort name|size] [--limit <N>]`
  - `fs search <root> <keyword> [--type all|doc|image|audio|video|archive|app|book|0-7] [--ext <ext>] [--include-dirs] [--limit <N>]` (`--type` and `--ext` are mutually exclusive)
  - `fs mkdir [-p|--parents] <path...>` (JSON: single path -> Entry object; multiple paths -> `{count, entries}`)
  - `fs rename <target> <new-name> [--dry-run] [--save-rollback <file>]`
  - `fs rename (--map <file> | --stdin) [--dry-run] [--save-rollback <file>]` (batch JSON `id` values/keys accept `<fid>` or `id:<fid>`; JSON `data` returns `{dry_run, planned, applied, skipped, conflicts, rollback}` — use `applied`, not `renamed`/`count`)
  - `fs mv <src...> <dst-dir> [--dry-run]` (batched 50/call)
  - `fs cp <src...> <dst-dir>` (batched 50/call)
  - `fs rm <target...> [--dry-run]` (pre-resolves all targets before batched 50/call delete into 115 recycle bin; uncached `id:<fid>` deletes skip extra `Stat` calls for batch speed, so `deleted[].name` may be `""` — capture full names from `--dry-run` `planned` when needed)
  - `fs flatten <dir> [--dry-run] [--keep-empty-dirs]` (batched move + bottom-up batched empty-dir removal)
  - `fs link <target> [--kind download|video|image] [--include-cookie]`
  - `fs upload <local-path> --to <cloud-dir|id:fid> [--name <remote-name>]` (max 5 GiB)

## 6. High-Frequency Task Recipes

### A. Tune & Run an RSS Subscription
1. `rss2cloud rss list --json`
2. `rss2cloud rss run --name <feed> --dry-run --json` (inspect `fetched`, `filtered`, `skipped_cached`, `items`)
3. `rss2cloud rss run --name <feed> --json`

### B. Submit Magnet Links by Cloud Directory
1. `rss2cloud fs ls /anime --dirs-only --json`
2. `rss2cloud magnet --stdin --dir id:<dir-id> --dry-run --json`
3. Remove `--dry-run` to submit, then verify with `rss2cloud task list -n 10 --json`.

### C. Search & Batch Move or Delete (Fast `id:<fid>` Workflow)
1. `rss2cloud fs search /anime "keyword" --type video --json`
2. Collect the returned entry IDs and pass them in a **single** batched command:
   - Move: `rss2cloud fs mv id:101 id:102 /archive --dry-run --json` then remove `--dry-run`
   - Delete: `rss2cloud fs rm id:101 id:102 --dry-run --json` then remove `--dry-run`

### D. Safe Batch Rename with Rollback
1. `rss2cloud fs search /anime "keyword" --type video --json`
2. Build a rename map (JSON array of `{path|id, new_name}` or `{id: new_name}` object).
3. Dry-run first and inspect `data.planned` / `data.conflicts`:
   `rss2cloud fs rename --map rename.json --dry-run --json`
4. Apply with rollback map and inspect `data.applied` / `data.skipped`:
   `rss2cloud fs rename --map rename.json --save-rollback rollback.json --json`
5. To revert, pass the saved rollback map:
   `rss2cloud fs rename --map rollback.json --json`

### E. Flatten Organization
1. Always preview first: `rss2cloud fs flatten /anime/pack --dry-run --json`
2. Inspect `planned_moves` and `planned_removals`.
3. Re-run without `--dry-run`.

### F. Upload (<=5 GiB) and Get Ticket Safely
- `rss2cloud fs mkdir -p /anime/2026/show --json`
- `rss2cloud fs upload ./episode01.mkv --to /anime/2026/show --json`
- `rss2cloud fs link id:<file-id> --kind download --json`
  (Defaults mask `Cookie` header and return `requires_cookie: true, cookie_included: false`. Only pass `--include-cookie` after explicit user consent.)
