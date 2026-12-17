.PHONY: test build windows web
test:
	go test ./...
build:
	go build ./cmd/...
windows:
	mkdir -p bin
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/venus-agent.exe ./cmd/agent
web:
	cd web && npm install && npm run build
