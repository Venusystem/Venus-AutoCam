# syntax=docker/dockerfile:1
# Venus Guard cloud API (venus-cloud).
# Build:  docker build --build-arg VERSION=1.2.3 -t venusguard/cloud .
# The same image runs the API (default), migrations (-migrate-only) and
# one-shot provisioning (-bootstrap-admin, legacy -bootstrap).
ARG GO_VERSION=1.27
FROM golang:${GO_VERSION}-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN go mod download && go mod verify
# Copy the whole module (filtered by .dockerignore) so go:embed'd metadata
# packages added by other workstreams are included.
COPY . .
ARG VERSION=0.0.0-dev
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/venus-cloud ./cmd/cloud

# Distroless static: no shell, no package manager, runs as uid 65532 (nonroot).
FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=0.0.0-dev
LABEL org.opencontainers.image.title="venus-guard-cloud" \
      org.opencontainers.image.vendor="ATOVA Technologies Ltd" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/venus-cloud /usr/local/bin/venus-cloud
USER nonroot:nonroot
EXPOSE 8080
ENV LISTEN_ADDR=0.0.0.0:8080
ENTRYPOINT ["/usr/local/bin/venus-cloud"]
