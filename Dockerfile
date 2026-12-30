# syntax=docker/dockerfile:1

# The build stage runs on the builder's own architecture and cross-compiles,
# so an arm64 image is not compiled under emulation. BUILDPLATFORM is set by
# BuildKit: it is the machine doing the build.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags="-s -w -X github.com/flarexes/gitback/internal/version.Version=${VERSION}" \
      -o /out/gitback ./cmd/gitback

# TODO: check whether Dependabot can update the Dockerfile to a newer alpine version.
FROM alpine:3.25

# GitBack runs git, tar and zstd. Alpine's own tar is BusyBox's; GNU tar is
# the one GitBack is tested with. tzdata is what makes -e TZ=... work, so
# timestamps and log file names follow your clock instead of UTC.
#
# The user is not root. UID 10001 is high so it will not clash with a host
# user. /data is owned by it, mode 0700 (it holds the token and your code), so
# a new named volume starts out writable by the user.
RUN apk add --no-cache git tar zstd tzdata \
    && adduser -D -u 10001 gitback \
    && install -d -o 10001 -g 10001 -m 0700 /data

COPY --from=build /out/gitback /usr/local/bin/gitback

# GITBACK_HOME keeps everything GitBack stores under /data. GitBack still
# looks up a home directory at startup, so HOME is set to a harmless place.
# It must not be /data: GitBack refuses a home that contains its default
# directories (~/.config/gitback, ~/.local/share/gitback, ...).
ENV HOME=/home/gitback \
    GITBACK_HOME=/data

USER 10001:10001

# Data lives in a volume, so it is not lost with a container run with --rm.
VOLUME /data

ENTRYPOINT ["gitback"]