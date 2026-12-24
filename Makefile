.PHONY: web build build-linux build-darwin build-windows build-all run test tidy clean

BINARY := bin/litecode
MAIN   := ./cmd/server
LDFLAGS := -trimpath -ldflags="-s -w"

web:
	npm --prefix web run build

build: web
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY) $(MAIN)

build-linux: web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o bin/litecode-linux-amd64 $(MAIN)

build-darwin: web
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o bin/litecode-darwin-arm64 $(MAIN)

build-windows: web
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o bin/litecode-windows-amd64.exe $(MAIN)

build-all: build-linux build-darwin build-windows

run:
	go run $(MAIN)

test:
	go test -v -race ./...

tidy:
	go mod tidy

clean:
	rm -rf bin/ web/dist/
