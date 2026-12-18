HOSTNAME=ardoq.com
NAMESPACE=terraform
NAME=ardoq
BINARY=terraform-provider-${NAME}
VERSION?=0.1.0
OS_ARCH?=$(shell go env GOOS)_$(shell go env GOARCH)

default: install

build:
	go build -o ${BINARY}

install: build
	mkdir -p ~/.terraform.d/plugins/${HOSTNAME}/${NAMESPACE}/${NAME}/${VERSION}/${OS_ARCH}
	mv ${BINARY} ~/.terraform.d/plugins/${HOSTNAME}/${NAMESPACE}/${NAME}/${VERSION}/${OS_ARCH}/

test:
	go test ./... -v

testacc:
	TF_ACC=1 go test ./internal/provider/ -v -timeout 30m

lint:
	go vet ./...
	go fmt ./...

generate:
	go generate ./...

clean:
	rm -f ${BINARY}

.PHONY: build install test testacc lint generate clean
