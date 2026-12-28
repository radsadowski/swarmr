#!/bin/sh
# fake-zellij.sh — test double for the zellij binary.
#
# Modes, selected by env:
#   FAKE_ZELLIJ_MODE=echo   print one argument per line (arg capture)
#   default                 emit fixture files per subcommand
#
# When FAKE_ZELLIJ_RECORD is set, every invocation appends its argv to
# that file, one argument per line.
TESTDATA_DIR="${TESTDATA_DIR:-.}"

if [ -n "$FAKE_ZELLIJ_RECORD" ]; then
  printf '%s\n' "$@" >> "$FAKE_ZELLIJ_RECORD"
fi

case "$FAKE_ZELLIJ_MODE" in
  echo) printf '%s\n' "$@"; exit 0 ;;
esac

case " $* " in
  *" list-panes "*)    cat "$TESTDATA_DIR/panes.json"; exit 0 ;;
  *" list-tabs "*)     cat "$TESTDATA_DIR/tabs.json"; exit 0 ;;
  *" list-sessions "*) cat "$TESTDATA_DIR/sessions.txt"; exit 0 ;;
  *" dump-screen "*)   cat "$TESTDATA_DIR/screen.txt"; exit 0 ;;
  *" new-tab "*)       echo 42; exit 0 ;;
  *" new-pane "*)      echo terminal_9; exit 0 ;;
  *" go-to-tab-by-id 999 "*) echo "Tab not found" >&2; exit 1 ;;
esac

# Actions with no output (write-chars, send-keys, close-pane, go-to-tab).
exit 0
