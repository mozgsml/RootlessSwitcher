VERSION ?= 0.1.0~dev6
ARCH ?= $(shell go env GOARCH)
OUT = dist/rootless-switcher_$(VERSION)_$(ARCH)
.PHONY: build test deb
build:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) go build -trimpath -ldflags="-s -w" -o dist/rootless-switcher-$(ARCH) .
test:
	go test ./...
	go vet ./...
deb: build
	@set -eu; stage=$$(mktemp -d); trap 'rm -rf "$$stage"' EXIT; \
	install -Dm755 dist/rootless-switcher-$(ARCH) "$$stage/usr/bin/rootless-switcher"; \
	install -Dm644 README.md "$$stage/usr/share/doc/rootless-switcher/README.md"; \
	for doc in SPEC.md SECURITY.md; do install -m644 "$$doc" "$$stage/usr/share/doc/rootless-switcher/"; done; \
	mkdir -p "$$stage/DEBIAN"; \
	sed -e 's/@VERSION@/$(VERSION)/g' -e 's/@ARCH@/$(ARCH)/g' packaging/control > "$$stage/DEBIAN/control"; \
	dpkg-deb -Zgzip --root-owner-group --build "$$stage" $(OUT).deb
