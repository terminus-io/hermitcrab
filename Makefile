.PHONY: build run test lint clean

APP_NAME := hermitcrab
CMD_DIR := ./cmd/hermitcrab
BUILD_DIR := ./build
IMG ?= hermitcrab:latest

# Build the binary.
build:
	go build -o $(BUILD_DIR)/$(APP_NAME) $(CMD_DIR)

# Build for Linux (static binary for Docker/K8s).
build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o $(BUILD_DIR)/$(APP_NAME) $(CMD_DIR)

# Run locally.
run:
	go run $(CMD_DIR)

# Run all tests.
test:
	go test ./...

# Run tests with race detector.
test-race:
	go test -race ./...

# Run linter (requires golangci-lint).
lint:
	golangci-lint run ./...

# Clean build artifacts.
clean:
	rm -rf $(BUILD_DIR)

# Docker build.
docker-build:
	docker build -t $(IMG) -f deploy/Dockerfile .

docker-push:
	docker push $(IMG)

# Format code.
fmt:
	go fmt ./...

# Vet code.
vet:
	go vet ./...
