# Go 平台核心：本機已有的 golang:1.24.8 構建，alpine:latest 運行（靜態二進制）
FROM golang:1.24.8 AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY gen ./gen
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/semnexus-core ./cmd/semnexus-core

FROM alpine:latest
RUN adduser -D -H -u 10001 semnexus
COPY --from=build /out/semnexus-core /usr/local/bin/semnexus-core
USER semnexus
EXPOSE 8080
ENTRYPOINT ["semnexus-core"]
