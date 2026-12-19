IMAGE:=tcli
TRIVY_IMAGE:=ghcr.io/aquasecurity/trivy
BIN=bin/tcli.exe

ifndef OS
  OS=linux
  BIN=bin/tcli
endif

ifeq ($(OS),Windows_NT)
	OS=windows
	BIN=bin/tcli.exe
endif

ifndef ARCH
  ARCH=amd64
endif

all:
	TCLI_CONFIG_ROOT=tools \
		go run cmd/main.go $(MODULE) $(TAG)


build:
	CGO_ENABLED=0 GOOS=$(OS) GOARCH=$(ARCH) \
	go build -o $(BIN) \
	-ldflags "-s -w" cmd/main.go

vendor:
	go mod vendor

vet:
	go vet ./...

imports:
	goimports -w .

tidy:
	go mod tidy

sanity: lint test trivy

lint:
	./tools/run_linter.sh

# The race detector needs cgo and a 48-bit virtual address space, which some
# hosts lack (e.g. Raspberry Pi kernels are 39/47-bit). Probe once and use it
# where it works. Override with `make test RACE=` or `make test RACE=-race`.
RACE ?= $(shell go test -race -count=1 -run '^$$' ./pkg/utils >/dev/null 2>&1 && echo -race)

test:
	[ -n "$(RACE)" ] || echo "note: -race is not supported on this host; running tests without it"
	TCLI_INTEGRATION=1 go test $(RACE) ./...

docker:
	docker build -t $(IMAGE) -f tools/Dockerfile .

docker_run:
	docker run --rm $(IMAGE)

trivy: docker
	docker run --rm \
	-v/var/run/docker.sock:/var/run/docker.sock \
	-v"$$HOME/Library/Caches:/root/.cache" \
	$(TRIVY_IMAGE) \
	image -q --severity HIGH,CRITICAL,MEDIUM,LOW --exit-code 1 $(IMAGE)

clean:
	go clean

ci_clean: clean
	docker logout

install: build
	./tools/install.sh

# INDEX_DELAY makes findPetsByStatus list a new pet only after a delay,
# e.g. make local_server INDEX_DELAY=8s
INDEX_DELAY ?= 0s

local_server:
	go run examples/_local_server/main.go -index_delay $(INDEX_DELAY)

.PHONY: all build vet imports tidy sanity lint gosec docker trivy clean install
.SILENT:
