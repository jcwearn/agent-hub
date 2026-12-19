# The controller: one static Go binary with the SPA embedded. The session
# pods' image (agent-host and the devbox toolchain) is separate and arrives
# with Phase 2.
#
# Base images are pinned by digest; Renovate bumps them.

FROM node:26-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS web

WORKDIR /src

COPY package.json package-lock.json ./
RUN npm ci

COPY tsconfig.json tsconfig.app.json tsconfig.node.json vite.config.ts ./
COPY web/ web/
RUN npm run build

FROM golang:1.27@sha256:6d027efad34ec364b07fab03a7e27202f8be911509c6145fd7c35cdc5f251f3c AS build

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
