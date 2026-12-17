FROM golang:1.23-bookworm AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -mod=mod -trimpath -o /out/venus-cloud ./cmd/cloud
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/* && useradd -r -u 10001 venus
COPY --from=build /out/venus-cloud /usr/local/bin/venus-cloud
USER 10001
ENTRYPOINT ["/usr/local/bin/venus-cloud"]
