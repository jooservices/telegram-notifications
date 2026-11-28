#!/usr/bin/env bash
set -euo pipefail

coverage_dir=$(mktemp -d)
trap 'rm -rf "$coverage_dir"' EXIT
mkdir "$coverage_dir/process"

go test -coverprofile="$coverage_dir/unit.out" ./...
go build -cover -o "$coverage_dir/api" ./cmd/api
if env -u DATABASE_URL GOCOVERDIR="$coverage_dir/process" "$coverage_dir/api" > "$coverage_dir/startup.log" 2>&1; then
  echo 'API unexpectedly started without DATABASE_URL' >&2
  exit 1
fi
go tool covdata textfmt -i="$coverage_dir/process" -o="$coverage_dir/process.out"
python3 scripts/check_coverage.py "$coverage_dir/unit.out" "$coverage_dir/process.out"
