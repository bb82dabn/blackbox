.PHONY: build frontend test test-go test-frontend e2e vet neat docker demo clean

GO ?= go
NPM ?= npm

frontend:
	cd frontend && $(NPM) run build
	mkdir -p internal/webui/dist
	cp -r frontend/dist/. internal/webui/dist/

build: frontend
	$(GO) build -o bin/blackbox ./cmd/blackbox
	$(GO) build -o bin/blackbox-recorder ./cmd/blackbox-recorder

test-go:
	$(GO) test ./...

test-frontend:
	cd frontend && $(NPM) run typecheck && $(NPM) test

test: test-go test-frontend

vet:
	$(GO) vet ./...

e2e:
	./scripts/e2e.sh

docker:
	docker build -t blackbox:local .

demo:
	docker compose --profile demo up -d

clean:
	rm -rf bin frontend/dist frontend/test-results frontend/playwright-report internal/webui/dist/assets
