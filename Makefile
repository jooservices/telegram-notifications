.DEFAULT_GOAL := build
.PHONY: web web-test e2e build migrate fmtcheck vet test test-integration smoke coverage precheck verify

# One install, whatever the number of parallel targets that need the dependencies.
web/node_modules: web/package-lock.json
	cd web && npm ci
	touch web/node_modules

# The console is built first because it is embedded into the API binary.
web: web/node_modules
	rm -rf internal/webui/dist/assets internal/webui/dist/index.html
	cd web && npm run build

web-test: web/node_modules
	cd web && npm run typecheck && npm run coverage

e2e: build
	@test -n "$$JOOTN_TEST_DATABASE_URL" || (echo 'JOOTN_TEST_DATABASE_URL is required' >&2; exit 1)
	cd web && npx playwright test

build: web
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

test: web-test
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

verify: precheck test-integration smoke coverage e2e
