.PHONY: deps test build build-server build-linux desktop desktop-linux desktop-windows windows-runtime clean install-tun-helper

BIN := bin

# Dependencies are pinned by go.mod/go.sum.
deps:
	go mod download

# Linux amd64 server is shipped next to the desktop app and uploaded by the VPS installer.
build-server:
	mkdir -p $(BIN)
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(BIN)/way-linux ./cmd/way

build-linux: build-server

build:
	mkdir -p $(BIN)
	go build -trimpath -o $(BIN)/way ./cmd/way

test:
	go test ./...

desktop: build-server
	mkdir -p $(BIN)
	go build -trimpath -o $(BIN)/way-desktop ./desktop
	cp desktop/assets/way-icon.png $(BIN)/way-icon.png

desktop-linux: desktop

# Build on Windows with Go 1.26+, CGO and a C compiler.
desktop-windows:
	powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/build.ps1

windows-runtime:
	powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/install-runtime.ps1 -Destination $(BIN)/runtime

install-tun-helper:
	sudo ./scripts/install-tun2socks-linux.sh

clean:
	rm -rf $(BIN)
