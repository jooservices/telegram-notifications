.PHONY: build migrate fmtcheck vet test test-integration smoke coverage precheck verify

build:
	go build -o bin/telegram-notifications-api ./cmd/api
	go build -o bin/telegram-notifications-migrate ./cmd/migrate
	go build -o bin/telegram-notifications-worker ./cmd/worker
	go build -o bin/telegram-notifications-retention ./cmd/retention
	install -m 755 deploy/systemd/run-worker-loop.sh bin/run-worker-loop.sh

migrate: build
	@test -n "$$DATABASE_URL" || (echo 'DATABASE_URL is required' >&2; exit 1)
	./bin/telegram-notifications-migrate

fmtcheck:
	@test -z "$$(gofmt -l cmd internal)"

vet:
	go vet ./...

test:
	go test ./...
	python3 -m unittest discover -s tests -p 'test_*.py'

test-integration: build
	@test -n "$$JOOTN_TEST_DATABASE_URL" || (echo 'JOOTN_TEST_DATABASE_URL is required' >&2; exit 1)
	DATABASE_URL="$$JOOTN_TEST_DATABASE_URL" ./bin/telegram-notifications-migrate
	go test -tags=integration ./...

smoke: build
	@test -n "$$JOOTN_TEST_DATABASE_URL" || (echo 'JOOTN_TEST_DATABASE_URL is required' >&2; exit 1)
	DATABASE_URL="$$JOOTN_TEST_DATABASE_URL" ./bin/telegram-notifications-migrate
	DATABASE_URL="$$JOOTN_TEST_DATABASE_URL" bash scripts/smoke.sh
	python3 scripts/test_smoke.py

coverage:
	bash scripts/coverage.sh

precheck: fmtcheck vet test

verify: precheck test-integration smoke coverage
