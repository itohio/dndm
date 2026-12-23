# Define the paths to the source code and build artifacts
BUILDDIR=./build

# Define the name of the binary and Docker image
# Get a list of directories in ./examples
TARGETS := $(notdir $(shell find ./examples -mindepth 1 -maxdepth 1 -type d))
BUILD_TARGETS := $(addprefix build-,$(TARGETS))

# Find directories with Dockerfiles
DOCKER_DIRS := $(wildcard ./examples/*/Dockerfile)
DOCKER_TARGETS := $(notdir $(dir $(DOCKER_DIRS)))
BUILD_DOCKER_TARGETS := $(addprefix docker-,$(DOCKER_TARGETS))

# Define the build flags for go build
BUILD_FLAGS=-ldflags="-s -w"

.PHONY: all
all: test build build-docker

.PHONY: build
build: $(BUILD_TARGETS)

# buf and protoc-gen-go are pinned Go tools in tools/ (DND-R9-tools); config in buf.yaml/buf.gen.yaml.
BUF=go tool -modfile=tools/buf/go.mod buf

.PHONY: proto
proto:
	$(BUF) generate

.PHONY: proto-lint
proto-lint:
	$(BUF) lint

# What CI runs for the protos: lint, regenerate, and fail when the checked-in generated code is
# not what a regenerate makes (both buf modules: the root one and examples/embedded/proto).
.PHONY: proto-check
proto-check:
	sh scripts/proto-check.sh

# Breaking-change check against a git ref, offline (buf reads the local .git). The default
# compares the working tree with the last commit; override, e.g. PROTO_BASE=.git\#ref=HEAD~1.
PROTO_BASE ?= .git\#ref=HEAD

# Go and TypeScript read each other's payloads, generated from the .proto files
# (examples/typescript/README.md). CI sets REQUIRE_TS=1.
.PHONY: ts-example
ts-example:
	cd examples/typescript && npm ci --ignore-scripts
	REQUIRE_TS=1 go test -count=1 -v ./examples/typescript/
	@# staged changes do not count (a pre-commit run); in CI the index is HEAD
	@st="$$(git status --porcelain -- examples/typescript/golden | grep -v '^[MADRC]  ')"; if [ -n "$$st" ]; then echo "$$st"; echo "ts-example: the golden files changed"; exit 1; fi

.PHONY: proto-breaking
proto-breaking:
	$(BUF) breaking --against '$(PROTO_BASE)'

.PHONY: mocks
mocks:
	mockery

.PHONY: gen
gen:
	# Run go generate to generate any required files
	go generate ./...

$(BUILD_TARGETS): 
	# Build the production binary
	go build $(BUILD_FLAGS) -o $(BUILDDIR)/$(@:build-%=%) ./cmd/$(@:build-%=%)

.PHONY: vulncheck
vulncheck: $(BUILDDIR)/
	GOBIN=$(BUILDDIR) go install golang.org/x/vuln/cmd/govulncheck@latest
	$(BUILDDIR)/govulncheck ./...

.PHONY: cover
cover:
	go test -coverprofile=.coverage.tmp ./...
	cat .coverage.tmp | grep -Ev '/mock_|/.*options.go' > .coverage
	go tool cover -func=.coverage

ifeq (,$(COUNT))
  COUNT := 3
endif

.PHONY: test
test:
	go test ./... -vet=all -v -count $(COUNT)

.PHONY: bench
bench:
	go test -bench=./...

ifeq (,$(N))
  N := 100
endif

.PHONY: run-bench
run-bench:
	for i in {1..$(N)}; do go run  ./examples/bench $(ARGS) 2>&1; done

.PHONY: clean
clean:
	# Remove the build artifacts
	rm -rf $(BUILDDIR)

.PHONY: install-tools
install-tools:
	go install github.com/vektra/mockery/v2@v2.42.3



.PHONY: help
help:
	@echo "Makefile for building, testing, and Dockerizing a Go application"
	@echo ""
	@echo "Usage:"
	@echo "  make gen                Generate necessary files"
	@echo "  make proto              Compile proto files"
	@echo "  make ts-example         Go and TypeScript read each other's payloads (needs node)"
	@echo "  make proto-check        Lint the protos and fail when the generated code is stale"
	@echo "  make mocks              Update interface mocks"
	@echo "  make all           	   Run tests, build binaries, and build docker images"
	@echo "  make build         	   Build all binaries"
	@echo "  make build-{target}     Build the production binary that is in ./cmd/{target}"
	@echo "  make vulncheck          Test packages for known vulnerabilities"
	@echo "  make cover              Run test coverage analysis"
	@echo "  make test               Run all tests"
	@echo "  make bench              Run benchmark tests"
	@echo "  make run-bench  ARGS="" Run example benchmark, N argument for run count, ARGS as arguments to executable"
	@echo "  make clean              Remove build artifacts"
	@echo "  make help               Display this help message"

.DEFAULT_TARGET: help
