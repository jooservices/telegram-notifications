#!/usr/bin/env bash
set -euo pipefail

smoke_port="${SMOKE_PORT:-18080}"
smoke_dir=$(mktemp -d)
export HTTP_ADDR="127.0.0.1:${smoke_port}"
./bin/telegram-notifications-api > "${smoke_dir}/server.log" 2>&1 &
server_pid=$!
trap 'kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; rm -rf "$smoke_dir"' EXIT

for _ in $(seq 1 40); do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    echo 'API process exited before becoming live' >&2
    exit 1
  fi
  if grep -q 'HTTP API listening on' "${smoke_dir}/server.log"; then
    if curl --silent --fail --max-time 2 "http://${HTTP_ADDR}/health/live" > "${smoke_dir}/live.json"; then
      break
    fi
  fi
  sleep 0.1
done

if ! kill -0 "$server_pid" 2>/dev/null || [[ ! -s "${smoke_dir}/live.json" ]]; then
  echo 'API did not become live' >&2
  exit 1
fi
live_response=$(cat "${smoke_dir}/live.json")
ready_response=$(curl --silent --fail --max-time 2 "http://${HTTP_ADDR}/health/ready")
if [[ "$live_response" != '{"status":"live"}' || "$ready_response" != '{"status":"ready"}' ]]; then
  echo 'health smoke contract failed' >&2
  exit 1
fi

unauthorized_status=$(curl --silent --max-time 2 --output "${smoke_dir}/unauthorized.json" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' --data '{"token":""}' "http://${HTTP_ADDR}/v1/operator/bots")
invalid_status=$(curl --silent --max-time 2 --output "${smoke_dir}/invalid.json" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' --header "Authorization: Bearer ${OPERATOR_API_KEY}" \
  --data '{"token":""}' "http://${HTTP_ADDR}/v1/operator/bots")
if [[ "$unauthorized_status" != '401' || "$invalid_status" != '422' ]]; then
  echo 'operator API smoke contract failed' >&2
  exit 1
fi

producer_status=$(curl --silent --max-time 2 --output "${smoke_dir}/producer.json" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --data '{"destination_id":"00000000-0000-0000-0000-000000000000","text":"hello"}' \
  "http://${HTTP_ADDR}/v1/producer/notifications")
if [[ "$producer_status" != '401' ]]; then
  echo 'producer authorization smoke contract failed' >&2
  exit 1
fi

echo 'health, operator and producer smoke: OK'
