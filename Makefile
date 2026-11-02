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

E2E = PINAKES_SETUP_TOKEN=e2e-setup-token PINAKES_PORT=8081 docker compose -p pinakes-e2e

e2e:           ## Browser tests on a throwaway stack (own project + volumes, port 8081)
	$(E2E) up --build -d --wait
	cd web && PINAKES_E2E_URL=http://localhost:8081 PINAKES_SETUP_TOKEN=e2e-setup-token npx playwright test; \
	  status=$$?; cd .. && $(E2E) down -v; exit $$status
