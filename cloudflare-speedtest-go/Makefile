.PHONY: build run clean test web web-install

# Build the application (embeds whatever is currently in static/)
build:
	go build -o bin/cloudflare-speedtest .

# Install frontend dependencies
web-install:
	cd ../web && npm install

# Build the frontend into static/ (not committed; required before `make build`)
web:
	cd ../web && npm run build

# Run the application
run: build
	./bin/cloudflare-speedtest

# Clean build artifacts
clean:
	rm -rf bin/
	go clean

# Run tests
test:
	go test -v ./...

# Format code
fmt:
	go fmt ./...

# Lint code
lint:
	golangci-lint run ./...

# Download dependencies
deps:
	go mod download
	go mod tidy

# Build for multiple platforms (run `make web` first to embed the frontend)
build-all:
	GOOS=windows GOARCH=amd64 go build -o bin/cloudflare-speedtest-windows-amd64.exe .
	GOOS=darwin GOARCH=amd64 go build -o bin/cloudflare-speedtest-darwin-amd64 .
	GOOS=linux GOARCH=amd64 go build -o bin/cloudflare-speedtest-linux-amd64 .
