# The controller: one static Go binary with the SPA embedded. The session
# pods' image (agent-host and the devbox toolchain) is separate and arrives
# with Phase 2.
#
# Base images are pinned by digest; Renovate bumps them.

FROM node:26-slim@sha256:d1bc497dd8ceb2b022365a924f667bca16d1cfe64079911ede70f426a8346818 AS web

WORKDIR /src

COPY package.json package-lock.json ./
RUN npm ci

COPY tsconfig.json tsconfig.app.json tsconfig.node.json vite.config.ts ./
COPY web/ web/
RUN npm run build

FROM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/
COPY --from=web /src/web/dist/ web/dist/

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/agent-hub ./cmd/agent-hub

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

COPY --from=build /out/agent-hub /usr/local/bin/agent-hub

EXPOSE 8080
USER 65532:65532

ENTRYPOINT ["/usr/local/bin/agent-hub"]
CMD ["controller"]
