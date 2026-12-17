FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mcp-base-datos ./cmd/server

FROM alpine:3.23

RUN addgroup -S appgroup && adduser -S appuser -G appgroup
WORKDIR /app
COPY --from=builder /out/mcp-base-datos /usr/local/bin/mcp-base-datos

USER appuser
EXPOSE 8004

ENTRYPOINT ["mcp-base-datos"]
