# TagProof service: Go server + Node scanner + Playwright browsers in one image.
#   docker build -t tagproof .
#   docker run -p 8080:8080 -e TAGPROOF_API_TOKEN=change-me -v tagproof-data:/data tagproof

FROM golang:1.26 AS server
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/tagproof-server ./cmd/tagproof-server

# The Playwright image ships Node and browsers matching the playwright version in package.json.
FROM mcr.microsoft.com/playwright:v1.66.1-noble
WORKDIR /app
COPY package.json package-lock.json tsconfig.json ./
# --ignore-scripts: "prepare" builds from src, which is copied next.
RUN npm ci --no-audit --no-fund --ignore-scripts
COPY src ./src
RUN npm run build && npm prune --omit=dev
COPY --from=server /out/tagproof-server /usr/local/bin/tagproof-server
RUN mkdir -p /data && chown pwuser /data
ENV TAGPROOF_ADDR=0.0.0.0:8080 TAGPROOF_DATA=/data TAGPROOF_CLI=/app/dist/cli.js
VOLUME /data
EXPOSE 8080
# TAGPROOF_PUBLIC_AUDIT=1 opens /audit to everybody; TAGPROOF_TRUST_PROXY=1 behind a reverse proxy.
USER pwuser
CMD ["tagproof-server"]
