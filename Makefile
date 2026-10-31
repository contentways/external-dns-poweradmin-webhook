GO ?= go
IMAGE ?= ghcr.io/contentways/external-dns-poweradmin-webhook
TAG ?= dev

LOCALBIN ?= $(CURDIR)/bin
E2E_DIR ?= $(CURDIR)/_e2e

.PHONY: build
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(LOCALBIN)/webhook .

.PHONY: test
test:
	$(GO) test -race ./...

.PHONY: lint
lint:
	golangci-lint run --build-tags e2e ./...

# Runs the provider against Poweradmin and PowerDNS started by hack/e2e/up.sh.
.PHONY: test-e2e
test-e2e:
	@E2E_DIR=$(E2E_DIR) hack/e2e/up.sh && \
	set -a && . $(E2E_DIR)/env && set +a && \
	$(GO) test -tags e2e -count=1 -run TestEndToEnd -v . ; \
	status=$$?; E2E_DIR=$(E2E_DIR) hack/e2e/down.sh; exit $$status

.PHONY: image
image:
	docker build --build-arg VERSION=$(TAG) -t $(IMAGE):$(TAG) .

.PHONY: clean
clean:
	-E2E_DIR=$(E2E_DIR) hack/e2e/down.sh
	rm -rf $(LOCALBIN) $(E2E_DIR)
