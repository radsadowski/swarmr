<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/lockup-light.svg">
    <img alt="swarmr" src="assets/lockup.svg" width="420">
  </picture>
</p>

# swarmr

Manage AI coding agent sessions in zellij tabs.

`swarmr` runs one agent session per zellij tab. Each session gets its own git worktree and branch. A floating dashboard shows every session on this machine with live status.

## What it does

- Each session runs in a zellij tab. The tab gets a worktree at `.worktrees/<slug>` and a branch at `swarmr/<slug>` in your repository.
- The agent reports hook events. `swarmr` turns them into live status states.
- Bare `swarmr` inside zellij opens a floating dashboard. The dashboard lists every session on this machine, across all projects.
- Kimchi is the day-1 agent. The hook integration writes Claude-format hooks. When Claude Code shares the same settings file, run `swarmr init --minimal`.

## Prerequisites

- [zellij](https://zellij.dev) 0.45 or later (`swarmr` uses `list-panes --json` and session targeting)
- git on PATH
- kimchi on PATH (the default agent, see [kimchi.dev](https://kimchi.dev))
- Go 1.27 or later to build

Run `swarmr doctor` to check all of these.

## Install

### Homebrew (macOS / Linux)

```sh
brew install radsadowski/swarmr/swarmr
```

### From source

```sh
make install
```

This builds the binary and copies it to `~/.local/bin`. The Makefile warns you when that directory is not on your PATH.

For development, run `make check` before committing. It runs `go vet` and the full test suite.

### Releases (maintainers)

In the `swarmr` repository, add the Actions secret `HOMEBREW_TAP_TOKEN` in **Settings → Secrets and variables → Actions**. Use a fine-grained token scoped to `radsadowski/homebrew-swarmr` only, with **Contents: Read and write**.

From a clean, up-to-date checkout of `main`, run:

```sh
scripts/release.sh 0.1.1 --dry-run
scripts/release.sh 0.1.1
```

Replace `0.1.1` with the next stable version. The script checks the code and pushes the version tag. The **Release to Homebrew** workflow then runs `make check`, updates the tap, and creates the GitHub release. Release one version at a time. If publication fails, fix the cause and rerun the failed workflow in the Actions tab. Do not move or recreate the tag.

## Quick start

1. Start a zellij session. Bare `swarmr` needs one.
2. Install the hook integration:

   ```sh
   swarmr init
   ```

   This merges hook entries into `~/.claude/settings.json`. It writes a `.bak` backup first. Running it again changes nothing.
3. Enable the Kimchi hook adapter:

   ```sh
   kimchi resources enable extensions.claude-code-hook-adapter
   ```

   Restart Kimchi after this. Sessions created with swarmr now report their status automatically.
4. Open the dashboard:

   ```sh
   swarmr
   ```
5. Create a session from the dashboard, or from a terminal:

   ```sh
   swarmr session new --slug fix-login
   ```

   This creates the worktree, the branch, the zellij tab, and starts the agent in the tab.
6. Watch the session state change as the agent works. See [How it works](#how-it-works) for the state list.
7. When you finish, stop or close the session:

   ```sh
   # stop, keep the worktree and the branch
   swarmr session stop --slug fix-login

   # stop and remove the worktree, keep the branch
   swarmr session close --slug fix-login --cleanup remove
   ```

## Command reference

| Command | What it does |
|---|---|
| `swarmr` | Open the dashboard in a floating zellij pane. Needs a zellij session. |
| `swarmr tui` | Run the dashboard in the current pane. |
| `swarmr init [--minimal]` | Merge the hook integration into `~/.claude/settings.json`. `--minimal` writes only the events Claude Code itself understands. |
| `swarmr hook` | Internal. Read one agent hook event from stdin. Always exits 0, so it never fails the agent. |
| `swarmr launch <session-id>` | Stamp the zellij tab identity into the session manifest, then exec the agent. Session tabs run this. |
| `swarmr session list` | List known sessions with state, project, branch, and age. |
| `swarmr session new --slug <name>` | Create a session: worktree, branch, zellij tab, agent. Optional: `--project <root>`, `--agent <kind>` (default `kimchi`). |
| `swarmr session close --slug <name>` | Stop a session and apply a cleanup choice: `--cleanup remove\|keep\|keep-branch` (default `keep`). |
| `swarmr session stop --slug <name>` | Stop a session. Keep the worktree and the branch. |
| `swarmr gc` | List stale manifests and orphaned worktrees. Removal runs in the dashboard: press `G`. |
| `swarmr doctor` | Check the environment: zellij, kimchi, git, hook config, state dir. |

## How it works

```mermaid
flowchart LR
    subgraph zellij["zellij session"]
        dash["swarmr dashboard (floating pane)"]
        tab["session tab"]
    end

    subgraph repo["your repository"]
        wt["worktree .worktrees/slug"]
        br["branch swarmr/slug"]
    end

    tab -- "swarmr launch id" --> agent["agent command (agents.kimchi.cmd)"]
    agent -- "runs in" --> wt
    agent -- "hook event on stdin" --> hook["swarmr hook"]
    hook -- "writes" --> state["manifest JSON in the state dir"]
    state -- "read" --> dash
    dash -- "watches panes" --> tab
```

`swarmr session new` creates the worktree at `<repo>/<worktrees_dir>/<slug>` and the branch at `<branch_prefix>/<slug>`. It adds the worktrees directory to `.gitignore`.

The new tab runs `swarmr launch <session-id>`. This stamps the tab identity into the session manifest and execs your configured agent command inside the worktree. The config also defines `resume_cmd` for resuming a stored conversation. The `{session_id}` placeholder becomes the stored Kimchi session id.

Every session manifest stores the current state. Hook events drive it:

| State | Trigger |
|---|---|
| `idle` | session started |
| `running` | prompt submitted, or any tool runs |
| `testing` | a test command runs (`go test`, `npm test`, `pytest`, `cargo test`, `make test`, and similar) |
| `planning` | the agent writes into `.kimchi/plans/` |
| `waiting` | the turn finished |
| `error` | a tool or the run failed |
| `dead` | session ended, or the zellij pane is gone |

Two known limits. `planning` is a heuristic trigger. `waiting` covers both a finished turn and a blocked approval.

## Configuration and state

Config file: `$XDG_CONFIG_HOME/swarmr/config.toml`, or `~/.config/swarmr/config.toml` by default. Every key is optional. A missing file means all defaults.

| Key | Default | Meaning |
|---|---|---|
| `worktrees_dir` | `.worktrees` | Directory inside the repo that holds session worktrees |
| `branch_prefix` | `swarmr` | Namespace for session branches |
| `stale_after` | `30m` | A session with no hook activity for this long counts as stale for gc |
| `agents.kimchi.cmd` | `kimchi` | Starts a fresh conversation, run inside the session worktree |
| `agents.kimchi.resume_cmd` | `kimchi -r {session_id}` | Resumes a stored conversation |
| `colors` | per-state codes | Maps each status state to an ANSI 256-color code |

State directory: `$XDG_STATE_HOME/swarmr`, or `~/.local/state/swarmr` by default. Each project gets a directory under `projects/`. Session manifests live at `projects/<project-key>/sessions/<session-id>.json`.

## Troubleshooting

- Run `swarmr doctor` first. It prints one line per check with a fix hint for every failure.
- Outside zellij, bare `swarmr` cannot open the floating pane. Use `swarmr tui` instead.
- `swarmr gc` lists leftovers. Open the dashboard and press `G` to remove them. Every removal asks for confirmation first.
- The hook command never fails your agent. It always exits 0. It prints problems to stderr at most.
- The default event set includes Kimchi extensions that Claude Code may not understand. When both agents share the settings file, use `swarmr init --minimal`.

## Brand

The mark shows a hexagonal hub with six agent dots around it: one coordinator and a swarm of workers.

<p align="center">
  <img src="assets/logo.svg" alt="swarmr mark" width="128">
</p>

| Asset | File |
|---|---|
| Mark | `assets/logo.svg`, `assets/logo.png` |
| Mark, one colour | `assets/logo-mono.svg` |
| Wordmark | `assets/wordmark.svg` (dark), `assets/wordmark-light.svg` (light) |
| Lockup | `assets/lockup.svg` (dark), `assets/lockup-light.svg` (light) |
| Favicons | `favicon.svg`, `favicon.ico`, `assets/favicon-*.png` |

The mark uses two colours from the state palette in `internal/config/config.go`: ANSI 39 for the agent dots and ANSI 208 for the hub. The dashboard header draws the mark with the same colours, so the header follows a custom `colors` config.

The dashboard header draws the mark with plain ASCII characters, one hub and six agent dots:

```text
*   *
 * # *
*   *
```

Plain ASCII renders the same in every terminal. A Unicode hexagon is missing from some fonts, and a wide glyph breaks the alignment of the rows below the header.

The wordmark uses [Space Grotesk](https://fonts.google.com/specimen/Space+Grotesk), under the SIL Open Font License 1.1. The licence text is in `assets/OFL-Space-Grotesk.txt`.
