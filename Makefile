SHELL := /bin/sh
.DEFAULT_GOAL := help

GO ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_PKG ?= github.com/moechs/xtemp/internal/version
VERSION_LDFLAGS ?= -X $(VERSION_PKG).Version=$(VERSION) -X $(VERSION_PKG).Commit=$(COMMIT) -X $(VERSION_PKG).BuildDate=$(BUILD_DATE)
BIN_DIR ?= bin
BIN ?= $(BIN_DIR)/xtemp
PKG ?= ./cmd/xtemp
CGO_ENABLED ?= 0
BUILD_FLAGS ?= -trimpath
LDFLAGS ?= -s -w
GO_TEST_FLAGS ?= -count=1
COVERAGE_FILE ?= coverage.out
COVERAGE_HTML ?= coverage.html

DIST_DIR ?= dist
RELEASE_GOOS ?= $(if $(GOOS),$(GOOS),$(shell $(GO) env GOOS))
RELEASE_GOARCH ?= $(if $(GOARCH),$(GOARCH),$(shell $(GO) env GOARCH))
RELEASE_BIN ?= $(DIST_DIR)/xtemp-$(RELEASE_GOOS)-$(RELEASE_GOARCH)
RELEASE_FLAGS ?= -trimpath
RELEASE_TAGS ?= netgo,osusergo
RELEASE_LDFLAGS ?= -s -w -buildid=

XTEMP_PORT ?= 5000
XTEMP_HOST ?=
IMAGE ?= xtemp
TAG ?= latest
CONTAINER ?= xtemp
DOCKER_VOLUME ?= xtemp-data
DOCKER_BUILD_FLAGS ?=
DOCKER_RUN_FLAGS ?=

.DELETE_ON_ERROR:

.PHONY: help all build release run test test-race test-external cover cover-html vet fmt fmt-check tidy check docker-build docker-run clean

help: ## Show available targets
	@printf 'Usage: make <target> [VAR=value ...]\n\n'
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_.-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: check build ## Run checks and build the binary

build: ## Build the static binary into bin/xtemp
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build $(BUILD_FLAGS) -ldflags="$(LDFLAGS) $(VERSION_LDFLAGS)" -o $(BIN) $(PKG)

release: ## Build an optimized static release binary into dist/
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=$(RELEASE_GOOS) GOARCH=$(RELEASE_GOARCH) $(GO) build \
		$(RELEASE_FLAGS) \
		-tags="$(RELEASE_TAGS)" \
		-ldflags="$(RELEASE_LDFLAGS) $(VERSION_LDFLAGS)" \
		-o $(RELEASE_BIN) \
		$(PKG)
	@printf 'Release binary: %s\n' $(RELEASE_BIN)

run: build ## Run the built server locally (override XTEMP_PORT or env vars)
	XTEMP_PORT=$(XTEMP_PORT) XTEMP_HOST=$(XTEMP_HOST) ./$(BIN) serve

test: ## Run unit and integration tests
	$(GO) test $(GO_TEST_FLAGS) ./...

test-race: ## Run tests with the race detector
	$(GO) test -race $(GO_TEST_FLAGS) ./...

test-external: ## Run MySQL/PostgreSQL repository contract tests (disposable DBs; set XTEMP_TEST_*_DSN)
	XTEMP_TEST_REQUIRE_EXTERNAL=1 $(GO) test -race $(GO_TEST_FLAGS) ./internal/repo -run TestExternalDatabases -v

cover: ## Generate coverage profile and print total coverage
	$(GO) test -covermode=atomic -coverprofile=$(COVERAGE_FILE) $(GO_TEST_FLAGS) ./...
	$(GO) tool cover -func=$(COVERAGE_FILE) | tail -n 1

cover-html: cover ## Generate an HTML coverage report
	$(GO) tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go sources
	gofmt -w cmd internal web

fmt-check: ## Check formatting without modifying files
	@files=$$(gofmt -l cmd internal web); \
	if [ -n "$$files" ]; then \
		printf 'gofmt required for:\n%s\n' "$$files"; \
		exit 1; \
	fi

tidy: ## Tidy go.mod and go.sum
	$(GO) mod tidy

check: fmt-check vet test-race ## Run formatting, vet and race tests

docker-build: ## Build the container image
	docker build $(DOCKER_BUILD_FLAGS) -t $(IMAGE):$(TAG) .

docker-run: docker-build ## Run the container image (override XTEMP_PORT, DOCKER_RUN_FLAGS or DOCKER_VOLUME)
	docker run --rm --name $(CONTAINER) -p $(XTEMP_PORT):5000 \
		-v $(DOCKER_VOLUME):/var/lib/xtemp \
		$(DOCKER_RUN_FLAGS) $(IMAGE):$(TAG)

clean: ## Remove build, release and coverage artifacts
	$(RM) -r $(BIN_DIR) $(DIST_DIR) $(COVERAGE_FILE) $(COVERAGE_HTML)
