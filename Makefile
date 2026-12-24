BINARY_NAME=tractstack-go
GO_FLAGS=-tags fts5

build:
	go build $(GO_FLAGS) -o $(BINARY_NAME) ./cmd/tractstack-go

run: build
	./$(BINARY_NAME)

clean:
	go clean
	rm -f $(BINARY_NAME)

fmt:
	go fmt ./...

check:
	go vet $(GO_FLAGS) ./...

test:
	go vet $(GO_FLAGS) ./...
	go test $(GO_FLAGS) ./...
	go test -run 'TestFailedActivationEvictsPool' ./internal/application/services

test-race:
	go test $(GO_FLAGS) -race ./...
