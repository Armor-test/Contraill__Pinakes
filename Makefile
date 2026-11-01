.PHONY: up down test test-unit web-check e2e

up:            ## Build and start app + MongoDB on http://localhost:8080
	docker compose up --build -d --wait

down:
	docker compose down

test: web-check ## All tests incl. Mongo integration (needs Docker)
	docker compose --profile test run --rm test

test-unit:     ## Fast tests without Docker (Mongo tests are skipped)
	cd backend && go vet ./... && go test -race ./...

web-check:
	cd web && npm ci && npm run lint && npm run build

e2e: up        ## Browser smoke tests against the running stack
	cd web && npx playwright test
