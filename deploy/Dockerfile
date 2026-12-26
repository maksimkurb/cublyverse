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

# --- yt-dlp ------------------------------------------------------------------
# Videos from Instagram (docs/INSTAGRAM_VIDEO.md). The official pre-unpacked
# build, pinned by version and SHA-256 (from the release's SHA2-256SUMS): an
# update changes the two ARG lines. It bundles its Python, curl_cffi and
# licences (_internal/THIRD_PARTY_LICENSES.txt, GPLv3+ as a whole).
# amd64 only: arm64 needs yt-dlp_linux_aarch64.zip and its own checksum.
FROM mirror.gcr.io/library/debian:bookworm-slim AS ytdlp

ARG YTDLP_VERSION=2026.12.12
ARG YTDLP_SHA256=37490532c844b62736f0625b355ef7af7f9006ffc7a7fcb51a4a0edd07294367

RUN test "$(dpkg --print-architecture)" = amd64 \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl unzip \
    && rm -rf /var/lib/apt/lists/*

RUN curl --fail --silent --show-error --location --retry 3 -o /tmp/yt-dlp.zip \
        "https://github.com/yt-dlp/yt-dlp/releases/download/${YTDLP_VERSION}/yt-dlp_linux.zip" \
    && echo "${YTDLP_SHA256}  /tmp/yt-dlp.zip" | sha256sum -c - \
    && unzip -q /tmp/yt-dlp.zip -d /opt/yt-dlp \
    && rm /tmp/yt-dlp.zip \
    && chmod -R a+rX,go-w /opt/yt-dlp \
    && /opt/yt-dlp/yt-dlp_linux --version

# --- Runtime ----------------------------------------------------------------
FROM mirror.gcr.io/library/debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata wget libolm3 ffmpeg \
    && rm -rf /var/lib/apt/lists/*

RUN useradd --system --create-home --uid 10001 cublyverse

COPY --from=build /out/cublyverse /usr/local/bin/cublyverse
# Owned by root and only readable and executable for the runtime user.
COPY --from=ytdlp /opt/yt-dlp /opt/yt-dlp

# State that must survive a container replacement lives here: the Matrix crypto
# database (MATRIX_CRYPTO_DB) is pointed at /data by the Compose example and the
# directory is owned by the runtime user, so a named volume mounted on it is
# writable.
RUN mkdir -p /data && chown cublyverse:cublyverse /data

USER cublyverse
WORKDIR /home/cublyverse

# Setting INSTAGRAM_YTDLP_PATH to an empty value turns Instagram videos off.
ENV HTTP_ADDR=:8080 \
    LOG_FORMAT=json \
    INSTAGRAM_YTDLP_PATH=/opt/yt-dlp/yt-dlp_linux

EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 \
    CMD wget --quiet --tries=1 --spider http://127.0.0.1:8080/readyz || exit 1

ENTRYPOINT ["cublyverse"]
CMD ["serve"]
