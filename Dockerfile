# Imagen del servidor de zdl.
# Se compila sin CGO: el SQLite es puro Go y el binario no necesita nada más.

FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=0.1.0
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X github.com/techdev-ortiz/zdl/internal/version.Version=${VERSION}" \
    -o /out/zdl-server ./cmd/zdl-server

FROM alpine:3.20
RUN adduser -D -H -u 10001 zdl && apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=build /out/zdl-server /usr/local/bin/zdl-server
COPY web /app/web

# La base y las claves van en el volumen; el proceso no corre como root.
RUN mkdir -p /datos && chown -R zdl:zdl /datos /app
USER zdl

EXPOSE 4100/tcp
EXPOSE 5353/udp

ENTRYPOINT ["/usr/local/bin/zdl-server"]
