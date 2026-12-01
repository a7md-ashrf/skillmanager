BINARY := skillmanager
PKG := ./cmd/skillmanager

.PHONY: all build install test vet fmt run clean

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
