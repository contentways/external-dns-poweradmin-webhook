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
	rm -rf $(LOCALBIN) $(E2E_DIR) $(CHART)/charts .dist

HELM ?= helm
CHART ?= deploy/charts/external-dns-poweradmin-webhook
READMEGEN ?= npx --yes @bitnami/readme-generator-for-helm@2

.PHONY: chart-lint
chart-lint: chart-deps
	$(HELM) lint --strict deploy/charts/common
	$(HELM) lint --strict $(CHART)

.PHONY: chart-readme
chart-readme:
	$(READMEGEN) -v $(CHART)/values.yaml -r $(CHART)/README.md -s $(CHART)/values.schema.json
	python3 hack/schema-overrides.py $(CHART)/values.schema.json $(CHART)/schema-overrides.json

.PHONY: chart-deps
chart-deps: export HELM_REPOSITORY_CONFIG := $(CURDIR)/.dist/repositories.yaml
chart-deps: export HELM_REPOSITORY_CACHE := $(CURDIR)/.dist/cache
chart-deps:
	mkdir -p .dist/cache
	$(HELM) repo add external-dns https://kubernetes-sigs.github.io/external-dns/ --force-update
	$(HELM) dependency build --skip-refresh $(CHART)
