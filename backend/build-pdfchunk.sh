#!/usr/bin/env bash
# Builds the pdfchunk CLI inside Docker and copies the binary to ./pdfchunk.
# The binary targets linux/amd64 and has no external dependencies beyond
# the pdftotext system binary (poppler-utils).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

docker build \
  --file - \
  --output "type=local,dest=${SCRIPT_DIR}" \
  "${SCRIPT_DIR}" \
  <<'EOF'
FROM golang:1.26-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/pdfchunk ./cmd/pdfchunk

FROM scratch
COPY --from=build /out/pdfchunk /pdfchunk
EOF

echo "Built: ${SCRIPT_DIR}/pdfchunk"
