VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X jove.run/jove/internal/cli.Version=$(VERSION)
export GOTOOLCHAIN := local

.PHONY: build web web-deps test vet check run clean

build: web
	go build -ldflags "$(LDFLAGS)" -o bin/jove ./cmd/jove

# The React UI, built into internal/web/dist/app and embedded in the binary.
web: web-deps
	cd web && npm run build

web-deps:
	@test -d web/node_modules || (cd web && npm ci --no-fund --no-audit)

test:
	go test ./...

vet:
	go vet ./...

check: vet web-deps
	go test -race -count=1 ./...
	cd web && npx tsc -b && npx vitest run

run: build
	./bin/jove server

clean:
	rm -rf bin internal/web/dist/app

# JOVE_DEPLOY_HOST=ec2-user@host JOVE_DEPLOY_KEY=path/to/key.pem make deploy
.PHONY: deploy
deploy: check
	./deploy/deploy.sh
