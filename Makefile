# Compilación y publicación de zdl.
#
# La clave pública del servidor NO se escribe en el código: entra al compilar
# con ZDL_SERVER_PUBKEY. Sin ella, `make build` se detiene y avisa.
#
#   make build ZDL_SERVER_PUBKEY=8f4d2a0e...
#   make dist  ZDL_SERVER_PUBKEY=8f4d2a0e...
#   make release ZDL_SERVER_PUBKEY=8f4d2a0e... VERSION=0.2.3

MODULE  := github.com/techdev-ortiz/zdl

# La versión publicada. El flujo de GitHub la cambia con VERSION=<etiqueta>.
VERSION ?= 0.2.3
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION)

ifneq ($(strip $(ZDL_SERVER_PUBKEY)),)
LDFLAGS += -X $(MODULE)/internal/client.PinnedServerKeyHex=$(strip $(ZDL_SERVER_PUBKEY))
endif

DIST      := dist
CLIENT    := ./cmd/zdl
SERVER    := ./cmd/zdl-server
FILESERVER:= ./cmd/zdl-fileserver

# Los cinco binarios de publicación. Termux usa su propio nombre para que el
# instalador lo elija sin dudar.
TARGETS  := linux-amd64 linux-arm64 linux-armv7 windows-amd64 termux-arm64
BINARIOS := zdl-linux-amd64 zdl-linux-arm64 zdl-linux-armv7 zdl-windows-amd64.exe zdl-termux-arm64

.PHONY: all build server fileserver test vet fmt clean check-key dist release $(TARGETS)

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

# Los cinco binarios, sin CGO, con la clave fija dentro y su SHA-256 al lado.
dist: check-key $(TARGETS)
	@cd $(DIST) && printf '%s\n' "$(VERSION)" > VERSION
	@cd $(DIST) && sha256sum $(BINARIOS) > SHA256SUMS
	@cd $(DIST) && for f in $(BINARIOS); do sha256sum "$$f" | awk '{ print $$1 }' > "$$f.sha256"; done
	@echo "--- $(DIST) ($(VERSION))"; ls -l $(DIST)
	@echo "--- $(DIST)/SHA256SUMS"; cat $(DIST)/SHA256SUMS

# Alias con el nombre viejo.
release: dist

linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-linux-amd64 $(CLIENT)

linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-linux-arm64 $(CLIENT)

linux-armv7:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-linux-armv7 $(CLIENT)

windows-amd64:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-windows-amd64.exe $(CLIENT)

# Termux es Linux sobre ARM64, sin CGO.
termux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
		-ldflags "$(LDFLAGS)" -o $(DIST)/zdl-termux-arm64 $(CLIENT)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

clean:
	rm -rf $(DIST) zdl zdl-server zdl-fileserver
