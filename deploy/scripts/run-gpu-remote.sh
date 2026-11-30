#!/usr/bin/env bash
# Mode A remote GPU lifecycle wrapper for Meridian gateway.
# Reuses already-healthy remote services, tracks health, and cleans up safely on stop.
set -euo pipefail

SVC="${1:-}"
ACTION="${2:-}"
HOLDER_PID="${3:-}"

case "$SVC" in
  vlm-vision) TUNNEL_PORT=19181 ;;
  image-gen)  TUNNEL_PORT=19182 ;;
  reranker)   TUNNEL_PORT=19185 ;;
  asr)        TUNNEL_PORT=19186 ;;
  tts)        TUNNEL_PORT=19187 ;;
  realtime)   TUNNEL_PORT=19188 ;;
  *)
    echo "Usage: $0 {vlm-vision|image-gen|reranker|asr|tts|realtime} {start|stop [pid]}" >&2
    exit 2
    ;;
esac

REMOTE_HOST="${MERIDIAN_GPU_SSH_HOST:-gpu-worker}"
SSH_CMD=(ssh -n -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 "$REMOTE_HOST")
HEALTH_URL="http://127.0.0.1:${TUNNEL_PORT}/health"

case "$ACTION" in
  start)
    if curl -fsS --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
      echo "[gpu-remote:${SVC}] Already healthy on 127.0.0.1:${TUNNEL_PORT}, reusing."
      EVER_HEALTHY=1
    else
      echo "[gpu-remote:${SVC}] Starting on ${REMOTE_HOST}..."
      "${SSH_CMD[@]}" "/srv/meridian/services/start-${SVC}.sh"
      EVER_HEALTHY=0
    fi

    trap 'exit 0' TERM INT
    FAILS=0
    while true; do
      sleep 5
      if curl -fsS --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then
        EVER_HEALTHY=1
        FAILS=0
      elif [ "$EVER_HEALTHY" -eq 1 ]; then
        FAILS=$((FAILS + 1))
        if [ "$FAILS" -ge 6 ]; then
          echo "[gpu-remote:${SVC}] Health check failed ${FAILS} times; exiting." >&2
          exit 1
        fi
      fi
    done
    ;;
  stop)
    echo "[gpu-remote:${SVC}] Stopping on ${REMOTE_HOST}..."
    "${SSH_CMD[@]}" "/srv/meridian/services/stop-${SVC}.sh" || true
    if [ -n "$HOLDER_PID" ] && kill -0 "$HOLDER_PID" 2>/dev/null; then
      kill -TERM "$HOLDER_PID" 2>/dev/null || true
    fi
    ;;
  *)
    echo "Unknown action: $ACTION" >&2
    exit 2
    ;;
esac
