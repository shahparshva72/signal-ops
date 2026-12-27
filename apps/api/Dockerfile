FROM golang:alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY apps/api ./apps/api
COPY tools/embed.go tools/mcp_bridge.py ./tools/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./apps/api/cmd/server && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./apps/api/cmd/migrate

FROM alpine:latest AS base
RUN apk add --no-cache ca-certificates
WORKDIR /app
USER 65532:65532

FROM base AS migrate
COPY --from=build /out/migrate /app/migrate
ENTRYPOINT ["/app/migrate"]
CMD ["up"]

FROM base AS server
COPY --from=build /out/server /app/server
EXPOSE 8080
ENTRYPOINT ["/app/server"]
