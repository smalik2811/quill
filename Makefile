.PHONY: build package run plot bench keydelay e2e vuln

# The latest release this code includes; version.txt is used if there is none.
VERSION ?= $(patsubst v%,%,$(shell git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null))
VERSION_FLAG = $(if $(VERSION),-X github.com/smalik2811/quill/internal/version.built=$(VERSION))

# Without debug symbols (-s -w) or this computer's paths (-trimpath). Crash
# reports still name functions and lines.
build:
	rm -rf ./build
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w $(VERSION_FLAG)" -o ./build/quill ./cmd/quill
	@echo "Binary built in 'build' directory"

# The file attached to a GitHub release.
package: build
	@tar -czf ./build/quill-linux-amd64.tar.gz --owner=0 --group=0 -C ./build quill -C .. LICENSE
	@cd ./build && sha256sum quill-linux-amd64.tar.gz > quill-linux-amd64.tar.gz.sha256

run:
	go run ./cmd/quill run

plot:
	go run ./cmd/plot/main.go

# Speed of the code itself; needs no devices.
bench:
	go test -run '^$$' -bench . -benchmem ./internal/quill

# Known vulnerabilities in Go and the libraries. Fails only if Quill's code can
# reach one.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# Delay added to each key, measured with a fake keyboard; asks for sudo.
# Runs under the same CPU limit as packaging/quill.service.
keydelay:
	@go test -c -o ./build/keydelay.test ./internal/quill
	@sudo systemd-run --scope --quiet -p CPUQuota=25% -p CPUQuotaPeriodSec=10ms \
		./build/keydelay.test -test.run '^TestKeyDelay$$' -keydelay

# The real program with fake keyboards; asks for sudo. It cannot see your own
# keyboards or desktop.
e2e: build
	@go test -c -o ./build/e2e.test ./e2e
	@sudo ./build/e2e.test -test.run '^TestQuill$$' -test.v -e2e -quill "$(CURDIR)/build/quill"
