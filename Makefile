SHELL := /bin/sh

APP := honeyprompt
PACKAGE := ./cmd/honeyprompt
VERSION_FILE := VERSION
VERSION ?= $(shell tr -d '[:space:]' < $(VERSION_FILE))
DIST := dist
GO ?= go
GOFLAGS ?= -trimpath
LDFLAGS := -s -w -X main.version=$(VERSION)
NODE_DIR := packages/node
NODE_PACKAGE := honeyprompt-$(VERSION).tgz

TARGETS := \
	windows-amd64 \
	linux-amd64 \
	darwin-amd64 \
	darwin-arm64

.PHONY: all build build-all package node-package checksums release test node-test verify clean $(TARGETS)

all: checksums

build:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP) $(PACKAGE)

build-all: $(TARGETS)

windows-amd64:
	@mkdir -p $(DIST)/$(APP)_$(VERSION)_windows_amd64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)_$(VERSION)_windows_amd64/$(APP).exe $(PACKAGE)

linux-amd64:
	@mkdir -p $(DIST)/$(APP)_$(VERSION)_linux_amd64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)_$(VERSION)_linux_amd64/$(APP) $(PACKAGE)

darwin-amd64:
	@mkdir -p $(DIST)/$(APP)_$(VERSION)_darwin_amd64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)_$(VERSION)_darwin_amd64/$(APP) $(PACKAGE)

darwin-arm64:
	@mkdir -p $(DIST)/$(APP)_$(VERSION)_darwin_arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(APP)_$(VERSION)_darwin_arm64/$(APP) $(PACKAGE)

package: build-all
	tar -czf $(DIST)/$(APP)_$(VERSION)_linux_amd64.tar.gz LICENSE -C $(DIST)/$(APP)_$(VERSION)_linux_amd64 $(APP)
	tar -czf $(DIST)/$(APP)_$(VERSION)_darwin_amd64.tar.gz LICENSE -C $(DIST)/$(APP)_$(VERSION)_darwin_amd64 $(APP)
	tar -czf $(DIST)/$(APP)_$(VERSION)_darwin_arm64.tar.gz LICENSE -C $(DIST)/$(APP)_$(VERSION)_darwin_arm64 $(APP)
	zip -q -9 -j $(DIST)/$(APP)_$(VERSION)_windows_amd64.zip LICENSE $(DIST)/$(APP)_$(VERSION)_windows_amd64/$(APP).exe

node-package:
	@mkdir -p $(DIST)
	@cd $(NODE_DIR) && npm pack --pack-destination $(abspath $(DIST))
	@test -f $(DIST)/$(NODE_PACKAGE)

checksums: package node-package
	@cd $(DIST) && if command -v sha256sum >/dev/null 2>&1; then \
		sha256sum \
			$(APP)_$(VERSION)_windows_amd64.zip \
			$(APP)_$(VERSION)_linux_amd64.tar.gz \
			$(APP)_$(VERSION)_darwin_amd64.tar.gz \
			$(APP)_$(VERSION)_darwin_arm64.tar.gz \
			$(NODE_PACKAGE) > SHA256SUMS; \
	else \
		shasum -a 256 \
			$(APP)_$(VERSION)_windows_amd64.zip \
			$(APP)_$(VERSION)_linux_amd64.tar.gz \
			$(APP)_$(VERSION)_darwin_amd64.tar.gz \
			$(APP)_$(VERSION)_darwin_arm64.tar.gz \
			$(NODE_PACKAGE) > SHA256SUMS; \
	fi

release: verify checksums

test:
	$(GO) test -count=1 ./...

node-test:
	@cd $(NODE_DIR) && npm test

verify:
	$(GO) test -race -count=1 ./...
	$(GO) vet ./...
	@cd $(NODE_DIR) && npm test

clean:
	rm -rf $(DIST) $(NODE_DIR)/dist
