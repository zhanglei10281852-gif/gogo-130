# syntax=docker/dockerfile:1.7

# ---- build stage ----
FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/patrol-scheduler ./cmd/server

# ---- runtime stage ----
FROM scratch
COPY --from=builder /out/patrol-scheduler /patrol-scheduler
COPY config.json /config.json
USER 65532:65532
EXPOSE 52640
ENTRYPOINT ["/patrol-scheduler", "-config", "/config.json"]
