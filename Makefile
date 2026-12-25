VERSION ?= $(shell node -p 'JSON.parse(require("fs").readFileSync("mygo.json","utf8")).version')
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X vibe-key-studio/internal/app.Version=$(VERSION) -X vibe-key-studio/internal/app.Commit=$(COMMIT) -X vibe-key-studio/internal/app.BuildDate=$(DATE)

.PHONY: dev frontend test-unit-fe test-e2e generate vet test test-race bench build-arm64 build-amd64 package-macos clean

dev:
	CGO_ENABLED=0 go tool mygo dev

frontend:
	npm --prefix frontend run build

test-unit-fe:
	npm --prefix frontend run test:unit

test-e2e:
	node scripts/e2e-regression.mjs

generate:
	CGO_ENABLED=0 go tool mygo generate

vet:
	CGO_ENABLED=0 go vet ./...

test: vet test-unit-fe
	CGO_ENABLED=0 go test -count=1 ./...

test-race:
	CGO_ENABLED=1 go test -race -count=1 ./...

bench:
	CGO_ENABLED=0 go test -run=^$$ -bench=. -benchmem -benchtime=100ms ./...

build-arm64: frontend
	CGO_ENABLED=0 go tool mygo build -platform darwin/arm64 -version "$(VERSION)" -skip-build-command -skip-dmg
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o "build/darwin-arm64/Vibe Key Studio.app/Contents/MacOS/Vibe Key Studio" .
	codesign --force --sign - "build/darwin-arm64/Vibe Key Studio.app/Contents/MacOS/Vibe Key Studio"
	codesign --force --sign - "build/darwin-arm64/Vibe Key Studio.app"

build-amd64: frontend
	CGO_ENABLED=0 go tool mygo build -platform darwin/amd64 -version "$(VERSION)" -skip-build-command -skip-dmg
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o "build/darwin-amd64/Vibe Key Studio.app/Contents/MacOS/Vibe Key Studio" .
	codesign --force --sign - "build/darwin-amd64/Vibe Key Studio.app/Contents/MacOS/Vibe Key Studio"
	codesign --force --sign - "build/darwin-amd64/Vibe Key Studio.app"

package-macos:
	bash scripts/package-macos.sh --arch arm64 --version "$(VERSION)"
	bash scripts/package-macos.sh --arch amd64 --version "$(VERSION)" --skip-frontend

clean:
	rm -rf build dist frontend/dist
