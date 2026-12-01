## FD Airband receiver (standalone). 64-bit targets only.
## Binaries: bin/fd-airband-<os>-<arch>[.exe]; run them with deploy/run.sh or run.ps1.
## Every build and test run advances the build number in version/build.num
## (commit it with your change). Without make: go run ./internal/dev build|test|race
##
##   make build               all five platforms (one build number)
##   make build-linux-amd64   build-linux-arm64   build-windows
##   make build-darwin-amd64  build-darwin-arm64
##   make test                make race

.PHONY: build build-linux-amd64 build-linux-arm64 build-windows build-darwin-amd64 \
        build-darwin-arm64 test race

DEV := go run ./internal/dev

build:
	$(DEV) build all
build-linux-amd64:
	$(DEV) build linux/amd64
build-linux-arm64:
	$(DEV) build linux/arm64
build-windows:
	$(DEV) build windows/amd64
build-darwin-amd64:
	$(DEV) build darwin/amd64
build-darwin-arm64:
	$(DEV) build darwin/arm64
test:
	$(DEV) test
race:
	$(DEV) race
