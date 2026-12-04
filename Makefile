VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X jove.run/jove/internal/cli.Version=$(VERSION)
export GOTOOLCHAIN := local

.PHONY: build web web-deps test vet check run clean release desktop desktop-dev desktop-deps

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

check: vet web-deps desktop-deps
	go test -race -count=1 ./...
	cd web && npx tsc -b && npx vitest run
	cd desktop && npx tsc -p tsconfig.json --noEmit && npx vitest run

run: build
	./bin/jove server

# The desktop app (desktop/): it starts the local server, shows the board in
# a window, and runs any number of runners from the menu bar.
#   make desktop-dev   open it with the jove in bin/; it uses a server already on :7070 (say from `make run`), or starts its own
#   make desktop       package it for macOS in dist/desktop: a DMG per CPU, each carrying a release build of jove
desktop-deps:
	@test -d desktop/node_modules || (cd desktop && npm ci --no-fund --no-audit)

desktop-dev: build desktop-deps
	cd desktop && npm run dev

desktop: web desktop-deps
	cd desktop && npx tsc -p tsconfig.json && npx vitest run
	@for arch in arm64 amd64; do \
		dir=$$(test $$arch = amd64 && echo x64 || echo $$arch); \
		echo "building jove for darwin/$$arch"; \
		GOOS=darwin GOARCH=$$arch CGO_ENABLED=0 go build -trimpath \
			-ldflags "-s -w $(LDFLAGS) -X jove.run/jove/internal/cli.DefaultServer=http://localhost:7070" \
			-o desktop/resources/bin/$$dir/jove ./cmd/jove || exit 1; \
	done
	cd desktop && npx electron-builder --mac --arm64 --x64 --publish never -c.extraMetadata.version=$(patsubst v%,%,$(VERSION))

clean:
	rm -rf bin dist internal/web/dist/app

# Release archives for the one-line installer (web/public/install.sh):
#   make release VERSION=v0.1.0 && gh release create v0.1.0 dist/release/*
# Release builds talk to http://localhost:7070 unless told otherwise.
RELEASE_TARGETS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64
release: check web
	rm -rf dist/release && mkdir -p dist/release
	@for t in $(RELEASE_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; echo "building $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath \
			-ldflags "-s -w $(LDFLAGS) -X jove.run/jove/internal/cli.DefaultServer=http://localhost:7070" \
			-o dist/release/jove ./cmd/jove || exit 1; \
		tar -czf dist/release/jove_$${os}_$${arch}.tar.gz -C dist/release jove; \
		rm dist/release/jove; \
	done
	cd dist/release && shasum -a 256 *.tar.gz > checksums.txt && cat checksums.txt

# The public installation site (docs/operations.md). jove itself runs only
# on people's own computers; there's no application server to deploy.
#   JOVE_DEPLOY_HOST=ec2-user@23.23.195.11 JOVE_DEPLOY_KEY=path/to/key.pem make deploy
.PHONY: deploy site deploy-site
deploy: deploy-site

site: web-deps
	cd web && npm run build:site

deploy-site:
	./deploy/deploy-site.sh

# Checks the public installation site the way the uptime workflow does,
# without touching issues (docs/operations.md).
.PHONY: uptime
uptime:
	./deploy/check-uptime.sh
