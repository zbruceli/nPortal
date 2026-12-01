BIN := nkn-miner-portal
FLAGS := -trimpath -ldflags='-s -w'

.PHONY: build run linux-amd64 linux-arm64 darwin-arm64 windows-amd64 clean

build:
	CGO_ENABLED=0 go build $(FLAGS) -o $(BIN) .

run: build
	./$(BIN)

linux-amd64 linux-arm64 darwin-arm64 windows-amd64:
	CGO_ENABLED=0 GOOS=$(word 1,$(subst -, ,$@)) GOARCH=$(word 2,$(subst -, ,$@)) \
		go build $(FLAGS) -o dist/$(BIN)-$@$(if $(findstring windows,$@),.exe,) .

clean:
	rm -rf $(BIN) dist
