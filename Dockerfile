# syntax=docker/dockerfile:1

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

FROM docker.io/golang:1.27.5 AS builder

ARG VERSION
ARG COMMIT
ARG BUILD_DATE

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X github.com/moechs/xtemp/internal/version.Version=${VERSION} -X github.com/moechs/xtemp/internal/version.Commit=${COMMIT} -X github.com/moechs/xtemp/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/xtemp \
    ./cmd/xtemp

FROM docker.io/alpine:3.25.1

ARG VERSION
ARG COMMIT
ARG BUILD_DATE

RUN addgroup -S -g 10001 xtemp \
    && adduser -S -D -h /var/lib/xtemp -u 10001 -G xtemp xtemp \
    && mkdir -p /var/lib/xtemp/store /var/lib/xtemp/db \
    && chown -R xtemp:xtemp /var/lib/xtemp \
    && chmod 0750 /var/lib/xtemp /var/lib/xtemp/store /var/lib/xtemp/db

WORKDIR /var/lib/xtemp

COPY --from=builder /out/xtemp /usr/local/bin/xtemp

LABEL org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"

USER xtemp

EXPOSE 5000

ENTRYPOINT ["/usr/local/bin/xtemp"]
CMD ["serve"]
