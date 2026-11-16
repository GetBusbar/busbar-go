# Busbar Admin API — Go SDK
#
# client.gen.go is generated from openapi.json and committed so consumers
# `go get` without regenerating. `make generate` re-derives it via the
# oapi-codegen tool version pinned in go.mod.

.PHONY: generate build vet test check-readme check-drift verify

override GOWORK := off
export GOWORK

generate:
	GOOS=$$(go env GOHOSTOS) GOARCH=$$(go env GOHOSTARCH) go generate ./...

build:
	go build ./...

vet:
	go vet ./...

test:
	go test ./...

check-readme:
	sh scripts/check-readme-versions.sh

check-drift: generate
	git diff --exit-code HEAD -- client.gen.go

verify: check-drift check-readme
	$(MAKE) build vet test
