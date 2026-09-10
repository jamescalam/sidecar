#!/bin/sh
# herdr plugin actions. herdr runs these with a minimal PATH and the caller's
# context in HERDR_* variables; the sidecar reads the session from
# HERDR_SOCKET_PATH's session directory when --session is not given.
set -eu
export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:${PATH:-}"
mode="${1:-open}"
bin="${HERDR_PLUGIN_ROOT:-$(dirname "$0")/..}/bin/herd-sidecar"
[ -x "$bin" ] || bin="herd-sidecar"
session_flag=""
# Derive the session name from the socket path herdr hands us
# (…/herdr/sessions/<name>/herdr.sock → <name>; the default socket has none).
case "${HERDR_SOCKET_PATH:-}" in
  */sessions/*/herdr.sock)
    s=${HERDR_SOCKET_PATH%/herdr.sock}
    s=${s##*/}
    session_flag="--session $s"
    ;;
esac
case "$mode" in
  open)   exec "$bin" open $session_flag ;;
  quit)   exec "$bin" quit $session_flag ;;
  attach)
    target="${HERDR_PANE_ID:-}"
    if [ -n "${HERDR_PLUGIN_CONTEXT_JSON:-}" ] && command -v jq >/dev/null 2>&1; then
      t=$(printf '%s' "$HERDR_PLUGIN_CONTEXT_JSON" | jq -r '.focused_pane_id // empty' 2>/dev/null || true)
      [ -n "$t" ] && target="$t"
    fi
    [ -n "$target" ] || { echo "sidecar: no focused pane" >&2; exit 1; }
    "$bin" presence $session_flag >/dev/null 2>&1 || "$bin" open $session_flag >/dev/null
    exec "$bin" attach "$target" $session_flag
    ;;
  *) echo "sidecar: unknown action $mode" >&2; exit 1 ;;
esac
