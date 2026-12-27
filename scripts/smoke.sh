#!/bin/sh
# swarmr smoke test.
#
# Automated steps: build, doctor, session create/list/close against a
# temp repo. The interactive steps (dashboard keys, live kimchi status,
# cross-session focus) print a checklist for a human to walk through in
# a real zellij session with kimchi installed.
set -eu

cd "$(dirname "$0")/.."
BIN="$(mktemp -d)/swarmr"
go build -o "$BIN" .
echo "built: $BIN"

echo
echo "== doctor =="
"$BIN" doctor || true

echo
echo "== scripted session lifecycle =="
if [ -z "${ZELLIJ_SESSION_NAME:-}" ]; then
  echo "NOTE: not inside zellij — 'session new' needs a zellij session to open a tab."
  echo "      Run this script from inside zellij for the full pass."
fi

REPO="$(mktemp -d)/smoke-repo"
mkdir -p "$REPO"
git -C "$REPO" init -q -b main
printf 'hello\n' > "$REPO/a.txt"
git -C "$REPO" add .
git -C "$REPO" -c user.name=t -c user.email=t@t commit -q -m init

"$BIN" session new --slug smoke-test --project "$REPO" --agent kimchi
test -d "$REPO/.worktrees/smoke-test" && echo "OK  worktree exists"
git -C "$REPO" rev-parse --verify -q refs/heads/swarmr/smoke-test >/dev/null && echo "OK  branch exists"
grep -q "^\.worktrees/$" "$REPO/.gitignore" && echo "OK  .gitignore updated"
"$BIN" session list | grep -q smoke-test && echo "OK  session listed"
"$BIN" session close --slug smoke-test --project "$REPO" --cleanup remove
test ! -d "$REPO/.worktrees/smoke-test" && echo "OK  worktree removed on close"

echo
echo "== interactive checklist (walk these in a live zellij + kimchi session) ="
cat <<'LIST'
[ ] 1. bare `swarmr` opens this dashboard in a floating pane
[ ] 2. dashboard lists sessions machine-wide, grouped by project
[ ] 3. `n` creates a session; kimchi opens in a named tab inside .worktrees/<slug>
[ ] 4. give the agent a task; the status moves idle -> running -> testing/waiting
[ ] 5. `s` sends a prompt; it lands in the agent pane
[ ] 6. `x` stops; the three cleanup choices behave as labeled
[ ] 7. `G` gc lists and removes stale items after confirmation
[ ] 8. run kimchi inside nvim :terminal — its row shows the right tab + status
[ ] 9. `swarmr init` installed hooks; `kimchi resources enable extensions.claude-code-hook-adapter` done
[ ] 10. in another zellij session, the dashboard still shows status; enter focuses there
LIST
echo
echo "smoke run complete."
