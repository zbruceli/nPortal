# syntax=docker/dockerfile:1

# ---- build: static, CGO-free binary (SQLite driver is pure Go) ----
FROM golang:1.26-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags='-s -w' -o /out/nkn-miner-portal . \
 && mkdir -p /out/data

# ---- runtime: empty image + binary + CA certs (~12 MB total) ----
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/nkn-miner-portal /nkn-miner-portal
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV PORTAL_LISTEN=0.0.0.0:8080 \
    PORTAL_DATA=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/nkn-miner-portal"]
