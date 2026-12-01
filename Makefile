VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X jove.run/jove/internal/cli.Version=$(VERSION)
export GOTOOLCHAIN := local

.PHONY: build web web-deps test vet check run clean release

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
	rm -rf bin dist internal/web/dist/app

# Release archives for the one-line installer (web/public/install.sh):
#   make release VERSION=v0.1.0 && gh release create v0.1.0 dist/release/*
# Release builds talk to https://jove.run unless told otherwise.
RELEASE_TARGETS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64
release: check web
	rm -rf dist/release && mkdir -p dist/release
	@for t in $(RELEASE_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; echo "building $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath \
			-ldflags "-s -w $(LDFLAGS) -X jove.run/jove/internal/cli.DefaultServer=https://jove.run" \
			-o dist/release/jove ./cmd/jove || exit 1; \
		tar -czf dist/release/jove_$${os}_$${arch}.tar.gz -C dist/release jove; \
		rm dist/release/jove; \
	done
	cd dist/release && shasum -a 256 *.tar.gz > checksums.txt && cat checksums.txt

# JOVE_DEPLOY_HOST=ec2-user@host JOVE_DEPLOY_KEY=path/to/key.pem make deploy
.PHONY: deploy
deploy: check
	./deploy/deploy.sh

# Backups (docs/operations.md), with the same JOVE_DEPLOY_HOST and
# JOVE_DEPLOY_KEY as deploy:
#   make backup-setup   install the daily backup on the host without redeploying jove
#   make backup-pull    copy the newest backup to ~/jove-backups/
.PHONY: backup-setup backup-pull
backup-setup:
	./deploy/backups.sh setup

backup-pull:
	./deploy/backups.sh pull

# Checks jove.run the way the uptime workflow does, without touching issues
# (docs/operations.md).
.PHONY: uptime
uptime:
	./deploy/check-uptime.sh
