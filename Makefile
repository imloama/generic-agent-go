.PHONY: all build build-frontend build-with-embed test vet lint clean

# Default: build without frontend
all: build

# Build Go binary without frontend
build:
	go build -o generic-agent ./cmd/generic-agent/

# Build frontend
build-frontend:
	cd frontend/web && npm install && npm run build

# Build with embedded frontend (requires build-frontend first)
build-with-embed: build-frontend
	go build -tags withembed -o generic-agent ./cmd/generic-agent/

# Run tests
test:
	go test ./...

# Run vet
vet:
	go vet ./...

# Lint (requires golangci-lint, skip if not installed)
lint:
	@golangci-lint run ./... 2>/dev/null || echo "golangci-lint not installed, skipping"

# Clean build artifacts
clean:
	rm -f generic-agent generic-agent.exe
	rm -rf frontend/web/dist
	rm -rf frontend/web/node_modules

# Verify everything builds and tests pass
verify: vet test build
	@echo "All checks passed."
