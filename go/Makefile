# Go gates. CI runs `make check`. The linters live in their own module (tools.mod),
# so they stay out of the dependencies of the binary.
.PHONY: build fmt lint vuln quality test check

build:
	go build ./...

fmt:
	go tool -modfile=tools.mod golangci-lint fmt ./...

lint:
	go vet ./...
	go tool -modfile=tools.mod golangci-lint fmt --diff ./...
	go tool -modfile=tools.mod golangci-lint run ./...

vuln:
	go tool -modfile=tools.mod govulncheck ./...

quality:
	go run ./tools/quality

test:
	go test ./...

check: build lint vuln quality test
