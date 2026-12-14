FROM --platform=$BUILDPLATFORM node:22-alpine AS ui
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /app/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags nomsgpack -trimpath -o /comicshelf ./cmd/server && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -o /comicshelf-ops ./cmd/ops

FROM node:22-bookworm-slim AS runtime
WORKDIR /app
COPY cmd/media/ ./cmd/media/
RUN cd cmd/media && npm ci --omit=dev --include=optional && node -e "require('sharp');require('@napi-rs/canvas');import('pdfjs-dist/legacy/build/pdf.mjs')" && mkdir -p /app/data && chown 10001:10001 /app/data
ENV TZ=Asia/Shanghai COMICSHELF_ADDR=:8080
COPY --from=build /comicshelf /usr/local/bin/comicshelf
COPY --chmod=755 cmd/server/entrypoint.sh /usr/local/bin/comicshelf-entry
RUN command -v setpriv && sed -i 's/\r$//' /usr/local/bin/comicshelf-entry
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=45s --retries=3 CMD ["comicshelf", "--healthcheck"]
STOPSIGNAL SIGTERM
ENTRYPOINT ["comicshelf-entry"]

# Build with --target operations for backup/restore, using PostgreSQL 17 tools.
FROM postgres:17-bookworm AS operations
COPY --from=build /comicshelf-ops /usr/local/bin/comicshelf-ops
WORKDIR /work
USER 10001:10001
ENTRYPOINT ["comicshelf-ops"]

FROM runtime AS release
