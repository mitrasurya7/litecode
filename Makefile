.PHONY: web build build-desktop build-deb build-linux build-darwin build-windows build-all run test tidy clean

VERSION ?= 0.2.4
BINARY := bin/litecode
MAIN   := ./cmd/server
LDFLAGS := -trimpath -ldflags="-s -w -X litecode/internal/api.Version=$(VERSION)"

web:
	npm --prefix web run build

build: web
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY) $(MAIN)

build-desktop: web
	CGO_ENABLED=1 go build -tags "production,webkit2_41" $(LDFLAGS) -o bin/litecode-desktop ./cmd/desktop

build-deb: build-desktop
	@rm -rf bin/deb
	@mkdir -p bin/deb/DEBIAN bin/deb/usr/local/bin bin/deb/usr/share/applications bin/deb/usr/share/icons/hicolor/256x256/apps
	@install -m 0755 bin/litecode-desktop bin/deb/usr/local/bin/litecode-desktop
	@install -m 0644 web/src/assets/litecode-app-icon.png bin/deb/usr/share/icons/hicolor/256x256/apps/litecode.png
	@printf 'Package: litecode-desktop\nVersion: $(VERSION)\nSection: devel\nPriority: optional\nArchitecture: amd64\nDepends: libgtk-3-0, libwebkit2gtk-4.1-0, git\nMaintainer: LiteCode\nDescription: Lightweight local AI coding orchestrator\n' > bin/deb/DEBIAN/control
	@printf '[Desktop Entry]\nType=Application\nName=LiteCode\nComment=Lightweight local AI coding orchestrator\nExec=/usr/local/bin/litecode-desktop\nIcon=litecode\nTerminal=false\nCategories=Development;IDE;\nStartupWMClass=litecode-desktop\n' > bin/deb/usr/share/applications/litecode.desktop
	@dpkg-deb --build --root-owner-group bin/deb bin/litecode-desktop_$(VERSION)_amd64.deb
	@rm -rf bin/deb
	@ls -lh bin/litecode-desktop_$(VERSION)_amd64.deb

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
