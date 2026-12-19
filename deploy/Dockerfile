# --- WebApp -----------------------------------------------------------------
# Pull official base images through Google's Docker Hub mirror; Docker Hub
# anonymous pulls are rate limited on shared GitHub runner IPs.
FROM mirror.gcr.io/library/node:24-bookworm-slim AS web

RUN npm install --global pnpm@12.6.0

WORKDIR /src/web

COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile

COPY web/ ./
# The type check covers the unit tests, and the units test imports the vectors
# it shares with the Go package.
COPY internal/features/food/units/testdata/vectors.json /src/internal/features/food/units/testdata/
RUN pnpm run build

# --- Go binary --------------------------------------------------------------
FROM mirror.gcr.io/library/golang:1.27-bookworm AS build

WORKDIR /src

# The Matrix transport uses libolm through cgo, so its headers are needed here.
RUN apt-get update \
    && apt-get install -y --no-install-recommends libolm-dev \
    && rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./
RUN go mod download

# The build context excludes web/dist; the WebApp is embedded from the previous
# stage so the binary serves it on its own.
COPY . .
COPY --from=web /src/web/dist ./web/dist

# cgo is required by the Matrix transport (SQLite crypto store).
ENV CGO_ENABLED=1
ARG VERSION=dev
RUN go build -trimpath \
    -ldflags="-s -w -X github.com/maksimkurb/cublyverse/internal/version.Version=${VERSION}" \
    -o /out/cublyverse ./cmd/cublyverse

# --- Runtime ----------------------------------------------------------------
FROM mirror.gcr.io/library/debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata wget libolm3 ffmpeg \
    && rm -rf /var/lib/apt/lists/*

RUN useradd --system --create-home --uid 10001 cublyverse

COPY --from=build /out/cublyverse /usr/local/bin/cublyverse

# State that must survive a container replacement lives here: the Matrix crypto
# database (MATRIX_CRYPTO_DB) is pointed at /data by the Compose example and the
# directory is owned by the runtime user, so a named volume mounted on it is
# writable.
RUN mkdir -p /data && chown cublyverse:cublyverse /data

USER cublyverse
WORKDIR /home/cublyverse

ENV HTTP_ADDR=:8080 \
    LOG_FORMAT=json

EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 \
    CMD wget --quiet --tries=1 --spider http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["cublyverse"]
CMD ["serve"]
