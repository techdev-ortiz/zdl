# Compilación y publicación de zdl.
#
# La clave pública del servidor NO se escribe en el código: entra al compilar
# con ZDL_SERVER_PUBKEY. Sin ella, `make build` se detiene y avisa.
#
#   make build ZDL_SERVER_PUBKEY=8f4d2a0e...
#   make release ZDL_SERVER_PUBKEY=8f4d2a0e... VERSION=v0.2.0

MODULE  := github.com/techdev-ortiz/zdl
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0)
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION)

ifneq ($(strip $(ZDL_SERVER_PUBKEY)),)
LDFLAGS += -X $(MODULE)/internal/client.PinnedServerKeyHex=$(strip $(ZDL_SERVER_PUBKEY))
endif

DIST      := dist
CLIENT    := ./cmd/zdl
SERVER    := ./cmd/zdl-server
FILESERVER:= ./cmd/zdl-fileserver

# Termux y Android usan linux-arm64.
TARGETS := linux-amd64 linux-arm64 windows-amd64

.PHONY: all build server fileserver test vet fmt clean check-key release $(TARGETS)

all: build

# Comprueba que la clave fija está puesta. Si falta, avisa y corta.
check-key:
	@if [ -z "$(strip $(ZDL_SERVER_PUBKEY))" ]; then \
		echo "error: falta ZDL_SERVER_PUBKEY."; \
		echo "Es la clave pública del servidor en hexadecimal (64 caracteres)."; \
		echo "Sácala con: zdl-server keys show"; \
		echo "Compila así: make build ZDL_SERVER_PUBKEY=<hex>"; \
		exit 1; \
	fi

# Binario del equipo actual, con la clave fija dentro.
build: check-key
	go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o zdl $(CLIENT)

server:
	go build -trimpath -buildvcs=false -ldflags "-X $(MODULE)/internal/version.Version=$(VERSION)" -o zdl-server $(SERVER)

fileserver:
	go build -trimpath -buildvcs=false -o zdl-fileserver $(FILESERVER)

# Los cuatro binarios de publicación, sin dependencias externas.
release: check-key $(TARGETS)
	@cd $(DIST) && sha256sum zdl-linux-amd64 zdl-linux-arm64 zdl-windows-amd64.exe > SHA256SUMS
	@echo "--- $(DIST)/SHA256SUMS"; cat $(DIST)/SHA256SUMS

linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-linux-amd64 $(CLIENT)

linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-linux-arm64 $(CLIENT)

windows-amd64:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-windows-amd64.exe $(CLIENT)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

clean:
	rm -rf $(DIST) zdl zdl-server zdl-fileserver
