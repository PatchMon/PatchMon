# Makefile for PatchMon Agent

# Build variables
BINARY_NAME=patchmon-agent
BUILD_DIR=build
# Where backend serves agents from (both must stay in sync)
AGENTS_REPO=../agents
AGENTS_DOCKER=../docker/compose_dev_data/agents
# The git tag is the single source of truth for the version; nothing in the
# repo declares it. `--abbrev=0` yields the bare nearest tag (e.g. v2.0.2)
# rather than v2.0.2-60-gABC, because the server parses versions as
# dot-separated ints and silently treats any suffix as 0.
#
# Override to test the update path deliberately:  make build VERSION=2.0.1
#
# A build with no -X at all is worse than a wrong version: the server reads the
# version out of the binary's build info, and a binary that declares none is
# refused outright, so those agents can never update. Fall back to a marker
# version rather than shipping one that is silently unstamped.
VERSION ?= $(patsubst v%,%,$(shell git describe --tags --abbrev=0 2>/dev/null))
VERSION_RESOLVED = $(if $(strip $(VERSION)),$(strip $(VERSION)),0.0.0-dev)
VERSION_X = -X patchmon-agent/internal/pkgversion.Version=$(VERSION_RESOLVED)
# AGENT_TRUSTED_KEY adds a base64 Ed25519 key and the devkey build tag, for dev and e2e builds only.
# AGENT_EDGE_KEYS=1 or AGENT_PREVIEW_KEYS=1 adds the edgekeys or previewkeys tag so the agent also
# trusts main-branch or pull request build signatures. Release builds set none of these.
TRUSTED_KEY_X = $(if $(strip $(AGENT_TRUSTED_KEY)),-X patchmon-agent/internal/release.extraTrustedKey=$(strip $(AGENT_TRUSTED_KEY)),)
# AGENT_TRUSTED_ROOT_KEY adds a base64 root key for key bundles and the devkey tag (dev and e2e only).
ROOT_KEY_X = $(if $(strip $(AGENT_TRUSTED_ROOT_KEY)),-X patchmon-agent/internal/release.extraRootKey=$(strip $(AGENT_TRUSTED_ROOT_KEY)),)
comma := ,
empty :=
space := $(empty) $(empty)
AGENT_BUILD_TAGS = $(strip $(if $(strip $(AGENT_TRUSTED_KEY)$(AGENT_TRUSTED_ROOT_KEY)),devkey) $(if $(filter 1,$(AGENT_EDGE_KEYS)),edgekeys) $(if $(filter 1,$(AGENT_PREVIEW_KEYS)),previewkeys))
DEVKEY_TAGS = $(if $(AGENT_BUILD_TAGS),-tags $(subst $(space),$(comma),$(AGENT_BUILD_TAGS)),)
# Strip debug info; inject the version resolved above.
LDFLAGS=-ldflags "-s -w $(VERSION_X) $(TRUSTED_KEY_X) $(ROOT_KEY_X)"
# Disable VCS stamping
BUILD_FLAGS=-buildvcs=false $(DEVKEY_TAGS)

# Go variables
GOBASE="$(shell pwd)"
GOBIN=$(GOBASE)/$(BUILD_DIR)
# Prefer go from PATH; fallback to /usr/local/go/bin for environments that need it
GO_CMD ?= "$(shell command -v go 2>/dev/null || echo /usr/local/go/bin/go)"
# Prefer golangci-lint from PATH when available
GOLANGCI_LINT_CMD ?= $(shell command -v golangci-lint 2>/dev/null || echo /root/go/bin/golangci-lint)

# Default target
.PHONY: all
all: build

# Build the application
.PHONY: build
build:
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	@CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME) ./cmd/patchmon-agent

# Build Linux binaries only (amd64, 386, arm64, arm)
.PHONY: build-linux
build-linux:
	@mkdir -p $(BUILD_DIR)
	@GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-linux-amd64 ./cmd/patchmon-agent
	@GOOS=linux GOARCH=386 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-linux-386 ./cmd/patchmon-agent
	@GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-linux-arm64 ./cmd/patchmon-agent
	@GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-linux-arm ./cmd/patchmon-agent

# Build FreeBSD binaries only (amd64, 386, arm64, arm)
.PHONY: build-freebsd
build-freebsd:
	@mkdir -p $(BUILD_DIR)
	@GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-freebsd-amd64 ./cmd/patchmon-agent
	@GOOS=freebsd GOARCH=386 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-freebsd-386 ./cmd/patchmon-agent
	@GOOS=freebsd GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-freebsd-arm64 ./cmd/patchmon-agent
	@GOOS=freebsd GOARCH=arm GOARM=6 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-freebsd-arm ./cmd/patchmon-agent

# Build Windows binaries only (amd64, arm64 — 32-bit Windows is not supported; Win10 x86 hit EOL 2025-10-14)
.PHONY: build-windows
build-windows:
	@mkdir -p $(BUILD_DIR)
	@GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-windows-amd64.exe ./cmd/patchmon-agent
	@GOOS=windows GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-windows-arm64.exe ./cmd/patchmon-agent

# Build macOS binaries only (arm64, amd64)
# The agent refuses a self-update that fails codesign -v, and Go only signs arm64.
ADHOC_SIGN = $(if $(filter Darwin,$(shell uname -s)),codesign -s - -f,true)

.PHONY: build-darwin
build-darwin:
	@mkdir -p $(BUILD_DIR)
	@GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-darwin-arm64 ./cmd/patchmon-agent
	@GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(GOBIN)/$(BINARY_NAME)-darwin-amd64 ./cmd/patchmon-agent
	@$(ADHOC_SIGN) $(GOBIN)/$(BINARY_NAME)-darwin-arm64 $(GOBIN)/$(BINARY_NAME)-darwin-amd64

# Universal macOS binary (requires lipo). Kept out of the patchmon-agent-* glob the image build copies.
.PHONY: build-darwin-universal
build-darwin-universal: build-darwin
	@mkdir -p $(GOBIN)/darwin-universal
	@lipo -create -output $(GOBIN)/darwin-universal/$(BINARY_NAME) $(GOBIN)/$(BINARY_NAME)-darwin-arm64 $(GOBIN)/$(BINARY_NAME)-darwin-amd64
	@$(ADHOC_SIGN) $(GOBIN)/darwin-universal/$(BINARY_NAME)

# Build all (Linux + FreeBSD + Windows + macOS) and copy to backend serve dirs
.PHONY: build-all
build-all: build-linux build-freebsd build-windows build-darwin
	@mkdir -p $(AGENTS_REPO) $(AGENTS_DOCKER)
	@for f in $(GOBIN)/$(BINARY_NAME)-linux-* $(GOBIN)/$(BINARY_NAME)-freebsd-* $(GOBIN)/$(BINARY_NAME)-windows-*.exe $(GOBIN)/$(BINARY_NAME)-darwin-arm64 $(GOBIN)/$(BINARY_NAME)-darwin-amd64; do \
		[ -f "$$f" ] && cp "$$f" $(AGENTS_REPO)/ && cp "$$f" $(AGENTS_DOCKER)/; \
	done
	@echo "Done. agents/ and docker/compose_dev_data/agents/ updated."

# Build all agent binaries into agents-prebuilt/ (for local Docker backend build)
.PHONY: build-all-for-docker
build-all-for-docker:
	@mkdir -p ../agents-prebuilt
	@$(MAKE) build-all
	@cp $(BUILD_DIR)/$(BINARY_NAME)-linux-* $(BUILD_DIR)/$(BINARY_NAME)-freebsd-* $(BUILD_DIR)/$(BINARY_NAME)-windows-*.exe $(BUILD_DIR)/$(BINARY_NAME)-darwin-arm64 $(BUILD_DIR)/$(BINARY_NAME)-darwin-amd64 ../agents-prebuilt/ 2>/dev/null || true
	@echo "Agent binaries copied to agents-prebuilt/"

# Install dependencies
.PHONY: deps
deps:
	@echo "Installing dependencies..."
	@$(GO_CMD) mod download
	@$(GO_CMD) mod tidy

# Run tests
.PHONY: test
test:
	@echo "Running tests..."
	@$(GO_CMD) test -v ./...

# Run tests with coverage
.PHONY: test-coverage
test-coverage:
	@echo "Running tests with coverage..."
	@$(GO_CMD) test -v -coverprofile=coverage.out ./...
	@$(GO_CMD) tool cover -html=coverage.out -o coverage.html

# Format code
.PHONY: fmt
fmt:
	@echo "Formatting code..."
	@$(GO_CMD) fmt ./...

# Verify code is formatted (fails if not; use in CI / pre-commit)
.PHONY: fmt-check
fmt-check:
	@echo "Checking code formatting..."
	@unformatted=$$(gofmt -l . 2>/dev/null); [ -z "$$unformatted" ] || (echo "Code is not formatted. Run 'make fmt'"; echo "$$unformatted"; exit 1)

# Run go vet
.PHONY: vet
vet:
	@echo "Running go vet..."
	@$(GO_CMD) vet ./...

# Lint code
.PHONY: lint
lint:
	@echo "Linting code..."
	@PATH="/usr/local/bin/go/bin:$$PATH" GOFLAGS="$(BUILD_FLAGS)" $(GOLANGCI_LINT_CMD) run --allow-parallel-runners

# Run all checks (format, vet, lint, test) - use before commit
.PHONY: check
check: fmt-check vet lint test

# Clean build artifacts
.PHONY: clean
clean:
	@echo "Cleaning build artifacts..."
	@rm -rf $(BUILD_DIR)
	@rm -f coverage.out coverage.html

# Install the binary to system
.PHONY: install
install: build
	@echo "Installing $(BINARY_NAME) to /usr/local/bin..."
	@sudo cp $(GOBIN)/$(BINARY_NAME) /usr/local/bin/
	@sudo chmod +x /usr/local/bin/$(BINARY_NAME)

# Show help
.PHONY: help
help:
	@echo "Available targets:"
	@echo "  build         Build the application"
	@echo "  build-linux   Build Linux binaries (amd64, 386, arm64, arm)"
	@echo "  build-freebsd Build FreeBSD binaries (amd64, 386, arm64, arm)"
	@echo "  build-windows Build Windows binaries (amd64, arm64)"
	@echo "  build-darwin  Build macOS binaries (arm64, amd64)"
	@echo "  build-darwin-universal  Build a universal macOS binary with lipo"
	@echo "  build-all     Build Linux + FreeBSD + Windows + macOS and copy to agents/"
	@echo "  build-all-for-docker  Build all binaries into agents-prebuilt/ for local Docker build"
	@echo "  deps          Install dependencies"
	@echo "  test          Run tests"
	@echo "  test-coverage Run tests with coverage"
	@echo "  fmt           Format code"
	@echo "  fmt-check     Verify code is formatted"
	@echo "  vet           Run go vet"
	@echo "  lint          Lint code"
	@echo "  check         Run fmt-check, vet, lint, test (pre-commit)"
	@echo "  clean         Clean build artifacts"
	@echo "  install       Install binary to /usr/local/bin"
	@echo "  help          Show this help message"
	@echo ""
