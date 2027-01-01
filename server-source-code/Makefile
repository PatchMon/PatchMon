.PHONY: build build-migrate build-linux test test-coverage fmt fmt-check vet lint check clean run run-pprof profile-heap profile-allocs sqlc-generate migrate-up migrate-down migrate-version help

BINARY := patchmon-server
MIGRATE_BINARY := migrate
BUILD_DIR := .
# Output dir for multi-arch builds (e.g. ../backend for non-Docker use)
BUILD_OUT_DIR ?= $(BUILD_DIR)
# The git tag is the single source of truth for the version; nothing in the
# repo declares it. `--abbrev=0` yields the bare nearest tag (e.g. v2.0.2)
# rather than v2.0.2-60-gABC: util.CompareVersions parses dot-separated ints
# and silently treats any suffix as 0, so "2.0.2-60-gABC" would compare as
# 2.0.0 and make every dev instance think an update is available.
#
# Override to test the update path deliberately:  make run VERSION=2.0.1
VERSION ?= $(patsubst v%,%,$(shell git describe --tags --abbrev=0 2>/dev/null))
VERSION_PKG := github.com/PatchMon/PatchMon/server-source-code/internal/config
VERSION_X := $(if $(strip $(VERSION)),-X $(VERSION_PKG).DefaultVersion=$(strip $(VERSION)))

# Community counts shown in the nav, login footer and setup wizard. The build
# pipeline reads them from https://patchmon.net/socialstats/<platform> and
# passes them in; see internal/social. Deliberately not fetched here, so
# `make build` never touches the network. Empty values are normal and make the
# handler fall back to its compiled-in defaults.
SOCIAL_PKG := github.com/PatchMon/PatchMon/server-source-code/internal/social
GITHUB_STARS ?=
DISCORD_MEMBERS ?=
YOUTUBE_SUBSCRIBERS ?=
LINKEDIN_FOLLOWERS ?=
SOCIAL_X := $(if $(strip $(GITHUB_STARS)),-X $(SOCIAL_PKG).GitHubStars=$(strip $(GITHUB_STARS))) \
	$(if $(strip $(DISCORD_MEMBERS)),-X $(SOCIAL_PKG).DiscordMembers=$(strip $(DISCORD_MEMBERS))) \
	$(if $(strip $(YOUTUBE_SUBSCRIBERS)),-X $(SOCIAL_PKG).YouTubeSubscribers=$(strip $(YOUTUBE_SUBSCRIBERS))) \
	$(if $(strip $(LINKEDIN_FOLLOWERS)),-X $(SOCIAL_PKG).LinkedInFollowers=$(strip $(LINKEDIN_FOLLOWERS)))

LDFLAGS := -ldflags "-s -w $(VERSION_X) $(SOCIAL_X)"
# Dev builds keep symbols for debugging, so they take the injected flags alone.
DEV_LDFLAGS := $(if $(strip $(VERSION_X)$(SOCIAL_X)),-ldflags "$(VERSION_X) $(SOCIAL_X)")
BUILD_FLAGS := -buildvcs=false
GO_CMD ?= $(shell command -v go 2>/dev/null || echo go)
GOLANGCI_LINT_CMD ?= $(shell command -v golangci-lint 2>/dev/null || echo golangci-lint)
# sqlc binary: prefer local install (go install), fall back to $GOPATH/bin.
# We intentionally do NOT use 'go run github.com/sqlc-dev/sqlc/cmd/sqlc@latest'
# because sqlc's go.mod contains replace directives, which breaks 'go run @latest'.
SQLC_CMD ?= $(shell command -v sqlc 2>/dev/null || echo $$(go env GOPATH)/bin/sqlc)

# Default target
all: build

sqlc-generate:
	@echo "Generating sqlc code..."
	@if [ ! -x "$(SQLC_CMD)" ]; then \
		echo "sqlc not found. Install it with:"; \
		echo "  go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0"; \
		echo "Or download a prebuilt binary from https://github.com/sqlc-dev/sqlc/releases"; \
		exit 1; \
	fi
	@$(SQLC_CMD) generate

build:
	@echo "Building $(BINARY)..."
	@$(GO_CMD) build -buildvcs=false $(DEV_LDFLAGS) -o $(BINARY) ./cmd/server

build-migrate:
	@echo "Building $(MIGRATE_BINARY)..."
	@$(GO_CMD) build -buildvcs=false -o $(MIGRATE_BINARY) ./cmd/migrate

# Build Linux binaries for all 4 archs (for non-Docker: systemd, bare metal, distro)
.PHONY: build-linux
build-linux:
	@mkdir -p $(BUILD_OUT_DIR)
	@echo "Building patchmon-server (linux amd64, 386, arm64, arm)..."
	@GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(BINARY)-linux-amd64 ./cmd/server
	@GOOS=linux GOARCH=386 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(BINARY)-linux-386 ./cmd/server
	@GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(BINARY)-linux-arm64 ./cmd/server
	@GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(BINARY)-linux-arm ./cmd/server
	@echo "Building migrate (linux amd64, 386, arm64, arm)..."
	@GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(MIGRATE_BINARY)-linux-amd64 ./cmd/migrate
	@GOOS=linux GOARCH=386 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(MIGRATE_BINARY)-linux-386 ./cmd/migrate
	@GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(MIGRATE_BINARY)-linux-arm64 ./cmd/migrate
	@GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 $(GO_CMD) build $(BUILD_FLAGS) $(LDFLAGS) -o $(BUILD_OUT_DIR)/$(MIGRATE_BINARY)-linux-arm ./cmd/migrate

TEST_FLAGS ?= $(if $(CI),-count=1)
# Go does not track files outside this module, so the tests that read one always run here. Add any new one.
UNCACHED_TESTS := -run '^Test(Windows|Intune|Entrypoint|NoCodeTestsForAPlatform|PatchAllPlanFollowsTheAgent|GuideListsEveryTool|LabelsAreTheOnesTheAppShows|ReleaseGuidesSay)' ./cmd/server ./internal/agents ./internal/hypervisor ./internal/license ./internal/mcpserver ./internal/notifications ./internal/store

test:
	@echo "Running tests..."
	@$(GO_CMD) test -v -count=1 -timeout 20m $(UNCACHED_TESTS)
	@$(GO_CMD) test -v -timeout 20m $(TEST_FLAGS) ./...

test-coverage:
	@echo "Running tests with coverage..."
	@$(GO_CMD) test -v -timeout 20m -coverprofile=coverage.out ./...
	@$(GO_CMD) tool cover -html=coverage.out -o coverage.html

# Format code (modifies files)
fmt:
	@echo "Formatting code..."
	@$(GO_CMD) fmt ./...

# Verify code is formatted (fails if not; use in CI)
fmt-check:
	@echo "Checking code formatting..."
	@unformatted=$$(gofmt -l . 2>/dev/null); [ -z "$$unformatted" ] || (echo "Code is not formatted. Run 'make fmt'"; echo "$$unformatted"; exit 1)

vet:
	@echo "Running go vet..."
	@$(GO_CMD) vet ./...

lint:
	@echo "Linting code..."
	@$(GOLANGCI_LINT_CMD) run --allow-parallel-runners ./...

# Run all checks (format, vet, lint, test) - use before commit
check: fmt-check vet lint test

clean:
	@echo "Cleaning build artifacts..."
	@rm -f $(BINARY) $(MIGRATE_BINARY)
	@rm -f $(BUILD_OUT_DIR)/$(BINARY)-linux-* $(BUILD_OUT_DIR)/$(MIGRATE_BINARY)-linux-* 2>/dev/null || true
	@rm -f coverage.out coverage.html

run: build
	./$(BINARY)

# Run with pprof enabled (dev)
run-pprof: build
	ENABLE_PPROF=true ./$(BINARY)

# Fetch heap profile. pprof listens on its own loopback-only port (PPROF_PORT,
# default 6060), not the main API port. For a remote server, tunnel first:
#   ssh -L $(PPROF_PORT):127.0.0.1:$(PPROF_PORT) <host>
PPROF_PORT ?= 6060

profile-heap:
	@curl -s "http://127.0.0.1:$(PPROF_PORT)/debug/pprof/heap" -o heap.prof
	@echo "Saved to heap.prof. View with: go tool pprof -http=:8080 heap.prof"

# Fetch allocs profile
profile-allocs:
	@curl -s "http://127.0.0.1:$(PPROF_PORT)/debug/pprof/allocs" -o allocs.prof
	@echo "Saved to allocs.prof"

# Database migrations (requires DATABASE_URL)
migrate-up:
	@test -n "$$DATABASE_URL" || (echo "DATABASE_URL is required" && exit 1)
	$(GO_CMD) run ./cmd/migrate up

migrate-down:
	@test -n "$$DATABASE_URL" || (echo "DATABASE_URL is required" && exit 1)
	$(GO_CMD) run ./cmd/migrate down

migrate-version:
	@test -n "$$DATABASE_URL" || (echo "DATABASE_URL is required" && exit 1)
	$(GO_CMD) run ./cmd/migrate version

help:
	@echo "Available targets:"
	@echo "  build          Build the application"
	@echo "  build-migrate  Build the migrate CLI binary"
	@echo "  build-linux    Build server+migrate for linux amd64,386,arm64,arm (non-Docker)"
	@echo "  test           Run tests; unchanged packages come from Go's cache (TEST_FLAGS=-count=1 runs all)"
	@echo "  test-coverage  Run tests with coverage"
	@echo "  fmt            Format code"
	@echo "  fmt-check      Verify code is formatted (CI)"
	@echo "  vet            Run go vet"
	@echo "  lint           Lint code (requires golangci-lint)"
	@echo "  check          Run fmt-check, vet, lint, test (pre-commit)"
	@echo "  clean          Clean build artifacts"
	@echo "  run            Build and run the server"
	@echo "  run-pprof      Build and run with pprof enabled"
	@echo "  profile-heap   Fetch heap profile (server must be running with pprof)"
	@echo "  profile-allocs Fetch allocs profile"
	@echo "  sqlc-generate  Generate sqlc code"
	@echo "  migrate-up     Run database migrations up"
	@echo "  migrate-down   Run database migrations down"
	@echo "  migrate-version Show migration version"
	@echo "  help           Show this help message"
