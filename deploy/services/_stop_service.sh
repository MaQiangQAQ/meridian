#!/usr/bin/env bash
# Whitelisted GPU service stop helper (prevents accidental interference with protected GPUs).
set -euo pipefail
SVC="$1"
PORT="$2"
PIDFILE="/srv/meridian/logs/${SVC}.pid"

case "$PORT" in
  18000|18001|18002|18003|18004|18005|18006|18007|18008) ;;
  *) echo "Refusing unmanaged port: $PORT" >&2; exit 2 ;;
esac

collect_descendants() {
  local p="$1"
  local kids
  kids=$(pgrep -P "$p" 2>/dev/null || true)
  for k in $kids; do
    collect_descendants "$k"
    echo "$k"
  done
}

PID=""
if [ -f "$PIDFILE" ]; then
  CAND="$(cat "$PIDFILE" 2>/dev/null || true)"
  if [[ "$CAND" =~ ^[0-9]+$ ]] && kill -0 "$CAND" 2>/dev/null; then
    PID="$CAND"
  fi
fi

if [ -z "$PID" ]; then
  PID=$(ss -tlnp 2>/dev/null | awk -v p="127.0.0.1:${PORT}" '$4 == p { if (match($0, /pid=([0-9]+)/, a)) { print a[1]; exit } }' || true)
fi

if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
  DESC=$(collect_descendants "$PID" || true)
  kill -TERM "$PID" 2>/dev/null || true
  for _ in $(seq 1 25); do
    kill -0 "$PID" 2>/dev/null || break
    sleep 1
  done
  kill -0 "$PID" 2>/dev/null && kill -KILL "$PID" 2>/dev/null || true
  for c in $DESC; do
    kill -0 "$c" 2>/dev/null && kill -TERM "$c" 2>/dev/null || true
  done
  sleep 1
  for c in $DESC; do
    kill -0 "$c" 2>/dev/null && kill -KILL "$c" 2>/dev/null || true
  done
fi

rm -f "$PIDFILE"
echo "Stopped ${SVC} (port ${PORT})"
