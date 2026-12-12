FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /synapse ./cmd/synapse

FROM debian:bookworm-slim
COPY --from=build /synapse /usr/local/bin/synapse
RUN install -d -m 0700 -o 65532 -g 65532 /var/lib/synapse/artifacts
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/synapse"]
