#!/usr/bin/env bash
set -euo pipefail

coverage_dir=$(mktemp -d)
trap 'rm -rf "$coverage_dir"' EXIT
mkdir "$coverage_dir/process"

test -n "${JOOTN_TEST_DATABASE_URL:-}" || { echo 'JOOTN_TEST_DATABASE_URL is required' >&2; exit 1; }
go test -tags=integration -coverpkg=./... -coverprofile="$coverage_dir/unit.out" ./...
go build -cover -o "$coverage_dir/api" ./cmd/api
if env -u DATABASE_URL GOCOVERDIR="$coverage_dir/process" "$coverage_dir/api" > "$coverage_dir/startup.log" 2>&1; then
  echo 'API unexpectedly started without DATABASE_URL' >&2
  exit 1
fi
go build -cover -o "$coverage_dir/migrate" ./cmd/migrate
if env -u DATABASE_URL GOCOVERDIR="$coverage_dir/process" "$coverage_dir/migrate" > "$coverage_dir/missing-database.log" 2>&1; then
  echo 'migration unexpectedly accepted missing DATABASE_URL' >&2
  exit 1
fi
DATABASE_URL="$JOOTN_TEST_DATABASE_URL" GOCOVERDIR="$coverage_dir/process" "$coverage_dir/migrate" > "$coverage_dir/migration.log" 2>&1
go build -cover -o "$coverage_dir/worker" ./cmd/worker
if env -u DATABASE_URL GOCOVERDIR="$coverage_dir/process" "$coverage_dir/worker" > "$coverage_dir/worker-startup.log" 2>&1; then
  echo 'worker unexpectedly started without DATABASE_URL' >&2
  exit 1
fi
go build -cover -o "$coverage_dir/retention" ./cmd/retention
if env -u DATABASE_URL GOCOVERDIR="$coverage_dir/process" "$coverage_dir/retention" > "$coverage_dir/retention-startup.log" 2>&1; then
  echo 'retention unexpectedly started without DATABASE_URL' >&2
  exit 1
fi
go tool covdata textfmt -i="$coverage_dir/process" -o="$coverage_dir/process.out"
python3 scripts/check_coverage.py "$coverage_dir/unit.out" "$coverage_dir/process.out"
