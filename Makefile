VERSION ?= 0.1.0
LDFLAGS := -s -w -X agyhub/internal/config.Version=$(VERSION)

.PHONY: web build build-all build-desktop test clean

web:
	cd web && npm install && npm run build

build: web
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/agyhub ./cmd/agyhub

build-win: web
	mkdir -p bin
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS) -H windowsgui" -o bin/AgyHub.exe ./cmd/agyhub-desktop

build-all: web
	mkdir -p bin
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/agyhub-windows-amd64.exe ./cmd/agyhub
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/agyhub-linux-amd64 ./cmd/agyhub
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/agyhub-linux-arm64 ./cmd/agyhub
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/agyhub-darwin-amd64 ./cmd/agyhub
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/agyhub-darwin-arm64 ./cmd/agyhub

test:
	go test -v ./...

clean:
	rm -rf bin web/dist
