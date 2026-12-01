## FD Airband receiver (standalone). 64-bit targets only.
## Binaries: bin/fd-airband-<os>-<arch>[.exe]; run them with deploy/run.sh or run.ps1.
##
##   make build               all five platforms
##   make build-linux-amd64   build-linux-arm64   build-windows
##   make build-darwin-amd64  build-darwin-arm64

BIN_DIR    := bin
BINARY     := fd-airband
BUILD_FILE := build.num
MAJOR      := 4
MINOR      := 0
PATCH      := 0
BUILD       = $(shell cat $(BUILD_FILE) 2>/dev/null | tr -d '[:space:]')
LDFLAGS     = -s -w -X main.version=$(MAJOR).$(MINOR).$(PATCH).$(BUILD)

.PHONY: build build-linux-amd64 build-linux-arm64 build-windows build-darwin-amd64 \
        build-darwin-arm64 bump

build: build-linux-amd64 build-linux-arm64 build-windows build-darwin-amd64 build-darwin-arm64

# One counter step per make invocation (the packager reads build.num).
bump:
	@n=$$(cat $(BUILD_FILE) 2>/dev/null || echo 0); echo $$((n + 1)) > $(BUILD_FILE)

define go_build
	CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) go build -trimpath -buildvcs=false -ldflags="$(LDFLAGS)" \
	    -o $(BIN_DIR)/$(BINARY)-$(3) ./cmd/airband
endef

build-linux-amd64: bump
	$(call go_build,linux,amd64,linux-amd64)

build-linux-arm64: bump
	$(call go_build,linux,arm64,linux-arm64)

build-windows: bump
	$(call go_build,windows,amd64,windows-amd64.exe)

build-darwin-amd64: bump
	$(call go_build,darwin,amd64,darwin-amd64)

build-darwin-arm64: bump
	$(call go_build,darwin,arm64,darwin-arm64)
