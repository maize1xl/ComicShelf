FROM node:22-alpine AS ui
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /app/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -tags nomsgpack -trimpath -o /comicshelf ./cmd/server

FROM node:22-bookworm-slim
WORKDIR /app
COPY cmd/media/ ./cmd/media/
RUN cd cmd/media && npm ci --omit=dev --include=optional && node -e "require('sharp');require('@napi-rs/canvas');import('pdfjs-dist/legacy/build/pdf.mjs')" && mkdir -p /app/data && chown 10001:10001 /app/data
ENV TZ=Asia/Shanghai COMICSHELF_ADDR=:8080
COPY --from=build /comicshelf /usr/local/bin/comicshelf
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["comicshelf"]
