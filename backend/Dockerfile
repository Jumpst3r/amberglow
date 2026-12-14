# Stage 1: Build Go binary
# Base images are pinned by digest so a re-pushed tag cannot change what we
# build on; Dependabot's docker ecosystem keeps tag and digest current.
#
# The image's Go version must be at least the `go` directive in go.mod. The
# official golang images set GOTOOLCHAIN=local, so a go.mod ahead of this image
# fails the build instead of downloading a toolchain at build time: bump the
# image (tag and digest) together with the directive.
FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CMD selects which binary to build: api (default), worker, egressgateway or
# dblpindex.
ARG CMD=api
RUN CGO_ENABLED=0 go build -o /out/app ./cmd/${CMD}

# Stage 2: Runtime
FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends \
    qpdf \
    poppler-utils \
    ca-certificates \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/app /usr/local/bin/app
# The licenses and notices of everything linked into the binary, which must
# travel with it (backend/scripts/third-party-notices.sh).
COPY --from=build /app/THIRD_PARTY_NOTICES.txt /usr/share/doc/amberglow/THIRD_PARTY_NOTICES.txt

# Bundle the browser-extension source so the API can serve it as a zip.
# Sourced via BuildKit additional context "extension" (see docker-compose.yml).
COPY --from=extension . /app/extension/

# docker-compose.yml's secrets (docker/secrets.sh): the setup service runs it
# from here and copies it into the secrets volume for the other services.
COPY docker/secrets.sh /usr/local/lib/amberglow/secrets.sh

# Drop root. The runtime shells out to qpdf and Poppler (pdftotext) over
# untrusted uploaded PDFs, and the worker also holds the Postgres,
# blob, Qdrant, and AI credentials — so any parser memory-safety escape must
# land as an unprivileged user, not root, inside that credential-rich
# container. A fixed high numeric UID/GID (no matching /etc/passwd entry
# needed) lets orchestrators assert runAsNonRoot and keeps ownership stable
# across rebuilds. The Go server binds :8080 (unprivileged) and every runtime
# write goes to $TMPDIR (see below) or a mounted volume, so nothing here needs
# to own the root filesystem; run with a read-only root filesystem where the
# platform allows it (see docker-compose*.yml).
# /data/storage is the mount point of the file store (STORAGE_DIR in
# docker-compose.yml), owned by the app user so a fresh named volume inherits
# that owner. Unused when a deployment stores files elsewhere. The same goes
# for the DBLP index and its build scratch (the dblp-index service).
RUN groupadd --gid 10001 app \
    && useradd --uid 10001 --gid 10001 --no-create-home --shell /usr/sbin/nologin app \
    && mkdir -p /data/storage && chown 10001:10001 /data/storage && chmod 700 /data/storage \
    && mkdir -p /data/dblp-index /data/dblp-build && chown 10001:10001 /data/dblp-index /data/dblp-build
# Parsers and upload staging write scratch under $TMPDIR; keep it off the root
# filesystem so a read-only rootfs still works. Mount a tmpfs (or writable
# volume) here at runtime. HOME points at the same writable spot so any library
# that consults it — fontconfig, pulled in by Poppler, caches under $HOME/.cache
# — has somewhere to write instead of failing on the read-only home (the user
# is created with --no-create-home).
ENV TMPDIR=/tmp HOME=/tmp
USER 10001:10001

EXPOSE 8080

ENTRYPOINT ["app"]
