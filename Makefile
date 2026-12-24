export GOMAXPROCS := 2

.PHONY: build test lint fmt bench e2e run
build:
	go build -p 1 -o repo-context .
test:
	go test -p 1 -race -v ./...
lint:
	go vet -p 1 -tags integration ./...
	golangci-lint run --concurrency 1 ./...
fmt:
	gofmt -w *.go
bench:
	REPO_CONTEXT_SCALE=1 go test -p 1 -count=1 -v -run '^TestScale$$' .
e2e:
	go test -p 1 -race -tags integration -v -run 'Test(MCP|Offline|CurrentClient|LogRedaction)$$' .
run: build
	./repo-context scan
