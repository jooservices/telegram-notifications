#!/usr/bin/env bash
set -euo pipefail

smoke_port="${SMOKE_PORT:-18080}"
smoke_dir=$(mktemp -d)
export HTTP_ADDR="127.0.0.1:${smoke_port}"
./bin/telegram-notifications-api > "${smoke_dir}/server.log" 2>&1 &
server_pid=$!
trap 'kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; rm -rf "$smoke_dir"' EXIT

for _ in $(seq 1 40); do
  if curl --silent --fail --max-time 2 "http://${HTTP_ADDR}/health/live" > "${smoke_dir}/live.json"; then
    break
  fi
  sleep 0.1
done

if [[ ! -s "${smoke_dir}/live.json" ]]; then
  echo 'API did not become live' >&2
  exit 1
fi
live_response=$(cat "${smoke_dir}/live.json")
ready_response=$(curl --silent --fail --max-time 2 "http://${HTTP_ADDR}/health/ready")
if [[ "$live_response" != '{"status":"live"}' || "$ready_response" != '{"status":"ready"}' ]]; then
  echo 'health smoke contract failed' >&2
  exit 1
fi

echo 'health smoke: OK'
