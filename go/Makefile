# Go gates. CI runs `make check`.
.PHONY: build fmt lint vuln quality test check

build:
	go build ./...

fmt:
	go tool golangci-lint fmt ./...

lint:
	go vet ./...
	go tool golangci-lint fmt --diff ./...
	go tool golangci-lint run ./...

vuln:
	go tool govulncheck ./...

quality:
	go run ./tools/quality

test:
	go test ./...

check: build lint vuln quality test
