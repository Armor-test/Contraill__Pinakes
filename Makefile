.PHONY: up down test test-unit e2e build-arm64 test-remote-db deploy e2e-remote

up: .env       ## Build and start app + MongoDB on http://localhost:8080
	docker compose up --build -d --wait

.env:          # random MongoDB passwords for the local stack (gitignored)
	@for k in PINAKES_MONGO_ROOT_PASSWORD PINAKES_MONGO_PASSWORD; do \
	  printf '%s=%s\n' $$k "$$(head -c 64 /dev/urandom | base64 | tr -dc A-Za-z0-9 | head -c 32)"; done > .env
	@chmod 600 .env

down:
	docker compose down

# --- Container-only checks (CI, or any machine with Docker) -------------------
# Tests use their own compose projects, so they never touch the dev stack's data.
# Throwaway stacks use a throwaway database password.
THROWAWAY_DB = PINAKES_MONGO_ROOT_PASSWORD=throwawayrootpassword PINAKES_MONGO_PASSWORD=throwawayapppassword
TEST = $(THROWAWAY_DB) docker compose -p pinakes-test --profile test
E2E  = $(THROWAWAY_DB) PINAKES_SETUP_TOKEN=e2e-setup-token PINAKES_COOKIE_SECURE=false PINAKES_PORT=8081 PINAKES_FAKE_DRIVE=1 \
       docker compose -p pinakes-e2e --profile e2e

test:          ## Go unit + Mongo integration, gofmt/vet, web lint/build, OpenAPI lint
	$(TEST) run --rm test && $(TEST) run --rm web-test; \
	  status=$$?; $(TEST) down -v; exit $$status

e2e:           ## Playwright in a container against a throwaway stack (port 8081)
	$(E2E) run --build --rm e2e; \
	  status=$$?; $(E2E) down -v; exit $$status

# --- Local dev machine + remote runtime host (e.g. a Raspberry Pi with CasaOS) --
REMOTE ?=
REMOTE_DIR = pinakes-deploy
REMOTE_HOST = $(shell ssh -G $(REMOTE) 2>/dev/null | awk '/^hostname /{print $$2}')
need-remote:
	@test -n "$(REMOTE)" || { echo "set REMOTE=<ssh host>"; exit 1; }

test-unit:     ## Local Go tests without Mongo (integration tests are skipped)
	cd backend && go vet ./... && go test -race ./...

test-remote-db: need-remote ## Local Go tests, Mongo on $(REMOTE) via SSH tunnel
	scripts/test-remote-db.sh $(REMOTE)

build-arm64:   ## Cross-compile the backend and build the SPA locally
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../build/pinakes ./cmd/pinakes
	cd web && npm run build
	mkdir -p build/data

# Ships prebuilt files and builds the tiny runtime image pinakes:local on $(REMOTE).
ship: need-remote build-arm64
	rsync -az --delete --relative build/pinakes build/data web/dist deploy compose.yaml $(REMOTE):$(REMOTE_DIR)/
	ssh $(REMOTE) 'cd $(REMOTE_DIR) && docker build -q -t pinakes:local -f deploy/Dockerfile.prebuilt . >/dev/null'

SECRETS ?= $(HOME)/.config/pinakes/google-oauth.env
CASAOS_SECRETS = /DATA/AppData/pinakes/secrets.env
deploy: ship   ## Install/update the CasaOS app on $(REMOTE) (port 8080)
	@{ [ -f "$(SECRETS)" ] && cat "$(SECRETS)"; true; } | ssh $(REMOTE) 'sudo sh $(REMOTE_DIR)/deploy/casaos/secrets.sh $(CASAOS_SECRETS)'
	ssh $(REMOTE) 'sed "s/__HOST__/$(REMOTE_HOST)/g" $(REMOTE_DIR)/deploy/casaos/docker-compose.yml | \
	  sudo install -D -m 0644 /dev/stdin /var/lib/casaos/apps/pinakes/docker-compose.yml && \
	  sudo mkdir -p /DATA/AppData/pinakes/mongo /DATA/AppData/pinakes/data && \
	  sudo chown 65532:65532 /DATA/AppData/pinakes/data && sudo chmod 700 /DATA/AppData/pinakes/data && \
	  sudo sh $(REMOTE_DIR)/deploy/casaos/enable-mongo-auth.sh $(CASAOS_SECRETS) && \
	  sudo docker compose -p pinakes -f /var/lib/casaos/apps/pinakes/docker-compose.yml up -d --wait'

E2E_REMOTE = cd $(REMOTE_DIR) && $(THROWAWAY_DB) PINAKES_SETUP_TOKEN=e2e-setup-token PINAKES_COOKIE_SECURE=false PINAKES_PORT=8081 PINAKES_FAKE_DRIVE=1 docker compose -p pinakes-e2e
e2e-remote: ship ## Throwaway stack on $(REMOTE):8081, Playwright runs locally
	ssh $(REMOTE) '$(E2E_REMOTE) up -d --wait --no-build app'
	cd web && PINAKES_E2E_URL=http://$(REMOTE_HOST):8081 \
	  PINAKES_SETUP_TOKEN=e2e-setup-token PINAKES_E2E_CHROMIUM=$${PINAKES_E2E_CHROMIUM:-$$(command -v chromium || true)} \
	  npx playwright test; status=$$?; ssh $(REMOTE) '$(E2E_REMOTE) down -v'; exit $$status
