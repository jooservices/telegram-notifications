.PHONY: build migrate fmtcheck vet test test-integration smoke coverage precheck verify

build:
	go build -o bin/telegram-notifications-api ./cmd/api

migrate:
	@test -n "$$DATABASE_URL" || (echo 'DATABASE_URL is required' >&2; exit 1)
	go run ./cmd/migrate

fmtcheck:
	@test -z "$$(gofmt -l cmd internal)"

vet:
	go vet ./...

test:
	go test ./...
	python3 -m unittest discover -s tests -p 'test_*.py'

test-integration: migrate
	@test -n "$$JOOTN_TEST_DATABASE_URL" || (echo 'JOOTN_TEST_DATABASE_URL is required' >&2; exit 1)
	go test -tags=integration ./...

smoke: build migrate
	@test -n "$$DATABASE_URL" || (echo 'DATABASE_URL is required' >&2; exit 1)
	bash scripts/smoke.sh
	python3 scripts/test_smoke.py

coverage:
	bash scripts/coverage.sh

precheck: fmtcheck vet test

verify: precheck test-integration smoke coverage
