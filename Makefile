BINARY := skillmanager
PKG := ./cmd/skillmanager

.PHONY: all build install test vet fmt run clean check fmt-check

all: build

build:
	go build -o $(BINARY) $(PKG)

install:
	go install $(PKG)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

run: build
	./$(BINARY)

clean:
	rm -f $(BINARY)

# check is the release gate: formatting, vet, tests (incl. race), build.
check: fmt-check vet test
	go test -race ./...
	go build ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || { echo "gofmt -l . not empty:"; gofmt -l .; exit 1; }
