# The session image: agent-host and the tools the agent works with. One pod
# per thread runs it (internal/sessions renders the pod), as uid 1000 with a
# read-only root filesystem: HOME and the workspace are on the thread's PVC,
# and /tmp is an emptyDir.
#
# Images are pinned by digest; Renovate bumps them, and the npm dependencies,
# but not gh, kubectl or kustomize, whose checksums it cannot update: bump
# GH_VERSION with both checksums from the release's gh_<version>_checksums.txt,
# KUBECTL_VERSION (the cluster's minor) with both from
# https://dl.k8s.io/release/v<version>/bin/linux/<arch>/kubectl.sha256, and
# KUSTOMIZE_VERSION with both from the kustomize/v<version> release's
# checksums.txt (its official image is amd64 only, so it is not copied from
# one).
#
# The other tools are copied from their official images, binaries only. Their
# versions follow what the repos the agent works on use: Go from go.mod, flux
# from the cluster's FluxInstance, tofu from cloudflare-infra's CI, and yq,
# kubeconform and kube-linter from k3s-cluster's CI. crane looks up the image
# digests those repos pin.

FROM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS go
FROM ghcr.io/fluxcd/flux-cli:v2.10.2@sha256:93ea80c999baa0638323fda24a74780ec74ae28c2866f8a1c8dfb39d0466122f AS flux
FROM mikefarah/yq:4.55.1@sha256:fa87b3ad7c976c0bed64906caf15d7038da29b47d70259a613aa7694de6dc71b AS yq
FROM ghcr.io/opentofu/opentofu:1.13.12-minimal@sha256:7fdf6e0597409a68306ea86a5d7866c38b63331007f75d44d5b50325790cf0a3 AS tofu
FROM ghcr.io/yannh/kubeconform:v0.8.0@sha256:faffaf43f95aa6425306e1ab8d6fcad72acb9049158f38e574c085ea1ec0f64e AS kubeconform
FROM gcr.io/go-containerregistry/crane:v0.22.1@sha256:1f968817b95790bed063f71175aa6b8ff879fa17064020415f3e18bb6e6a36e1 AS crane
FROM stackrox/kube-linter:v0.8.3@sha256:f2bfce7879206d32f69ab6572c376f916643f54ca291ac38cf7d01ef591ff3f9 AS kube-linter
# Matches agent-hub's .golangci-lint-version; make lint falls back to go run
# when they differ.
FROM golangci/golangci-lint:v2.16.0@sha256:8e228091f8898f4c47250baee41ec2a45efe3a4e8d34872a3d041b05ce86ff93 AS golangci-lint

FROM node:26-slim@sha256:93330489917cc57bb5e8a42bed374e39b892d93bb7b8389b61e2a139f434016c AS tools

ARG TARGETARCH
ARG GH_VERSION=2.106.1
ARG GH_SHA256_amd64=1bbab1a7006c882dcfb729ea48dd592958b0a681b38da26692018f941955266d
ARG GH_SHA256_arm64=b661012cb007e5bb27ddc95946c1a4280d266f93af0c99cae7623b7480b72024

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/*
RUN set -eu; \
    case "$TARGETARCH" in amd64) sum="$GH_SHA256_amd64" ;; arm64) sum="$GH_SHA256_arm64" ;; *) echo "no gh for $TARGETARCH"; exit 1 ;; esac; \
    curl -fsSL -o /tmp/gh.tgz "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz"; \
    echo "${sum}  /tmp/gh.tgz" | sha256sum -c -; \
    tar -xzf /tmp/gh.tgz -C /tmp; \
    install -m 0755 "/tmp/gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh" /usr/local/bin/gh

ARG KUBECTL_VERSION=1.36.6
ARG KUBECTL_SHA256_amd64=29818b6729dc9262b692307470d0558d027725e738be5dd47c760261868a2634
ARG KUBECTL_SHA256_arm64=35507ef408c3d38849e5d3203e18f8e861db822aa664101a9ced0869edd06046
RUN set -eu; \
    case "$TARGETARCH" in amd64) sum="$KUBECTL_SHA256_amd64" ;; arm64) sum="$KUBECTL_SHA256_arm64" ;; *) echo "no kubectl for $TARGETARCH"; exit 1 ;; esac; \
    curl -fsSL -o /tmp/kubectl "https://dl.k8s.io/release/v${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl"; \
    echo "${sum}  /tmp/kubectl" | sha256sum -c -; \
    install -m 0755 /tmp/kubectl /usr/local/bin/kubectl

ARG KUSTOMIZE_VERSION=5.8.3
ARG KUSTOMIZE_SHA256_amd64=cb9e31198d3f63b44848bd0afc4c8efc56e6cfef9c93a4a39a211940e6decd61
ARG KUSTOMIZE_SHA256_arm64=9867b76482cfc6d25b546abc1d2b5a32bd137505aba640649b4b378f64f6d68f
RUN set -eu; \
    case "$TARGETARCH" in amd64) sum="$KUSTOMIZE_SHA256_amd64" ;; arm64) sum="$KUSTOMIZE_SHA256_arm64" ;; *) echo "no kustomize for $TARGETARCH"; exit 1 ;; esac; \
    curl -fsSL -o /tmp/kustomize.tgz "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv${KUSTOMIZE_VERSION}/kustomize_v${KUSTOMIZE_VERSION}_linux_${TARGETARCH}.tar.gz"; \
    echo "${sum}  /tmp/kustomize.tgz" | sha256sum -c -; \
    tar -xzf /tmp/kustomize.tgz -C /tmp kustomize; \
    install -m 0755 /tmp/kustomize /usr/local/bin/kustomize

FROM node:26-slim@sha256:93330489917cc57bb5e8a42bed374e39b892d93bb7b8389b61e2a139f434016c

# tini as PID 1: Node reaps nothing, so a killed tool process would otherwise
# stay a zombie. make runs the repos' checks; gcc and libc6-dev let
# `go test -race` build (the race detector needs cgo).
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq ripgrep tini \
      make gcc libc6-dev \
      python3 python3-pip python3-venv \
 && rm -rf /var/lib/apt/lists/*

# Chromium's headless shell and its system libraries, for `make screenshots`.
# An early layer, so code changes don't re-pull it. The version must match
# playwright-core in the root package.json (src/screenshot.test.ts checks).
ARG PLAYWRIGHT_VERSION=1.65.2
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright
RUN npx -y playwright-core@${PLAYWRIGHT_VERSION} install --with-deps --only-shell chromium \
 && rm -rf /var/lib/apt/lists/* /root/.npm

COPY --from=tools /usr/local/bin/gh /usr/local/bin/kubectl /usr/local/bin/kustomize /usr/local/bin/
COPY --from=go /usr/local/go /usr/local/go
COPY --from=flux /usr/local/bin/flux /usr/local/bin/flux
COPY --from=yq /usr/bin/yq /usr/local/bin/yq
COPY --from=tofu /usr/local/bin/tofu /usr/local/bin/tofu
COPY --from=kubeconform /kubeconform /usr/local/bin/kubeconform
COPY --from=kube-linter /kube-linter /usr/local/bin/kube-linter
COPY --from=crane /ko-app/crane /usr/local/bin/crane
COPY --from=golangci-lint /usr/bin/golangci-lint /usr/local/bin/golangci-lint

WORKDIR /opt/agent-host
COPY package.json package-lock.json ./
# Installs the SDK's native Claude binary for this architecture now, so pods
# don't download it on every start.
RUN npm ci --omit=dev --no-audit --no-fund && npm cache clean --force
COPY entrypoint.sh ./
COPY src/ src/

# What a tool installs goes under HOME, on the thread's PVC: `go install` and
# `pip install --user` binaries, tofu's plugins. The Go, npm and lint caches
# go to /cache, a node-local emptyDir, because building through the PVC's
# NFS share is slow; they refill after a pod restart. GOTOOLCHAIN=local keeps
# go from downloading another toolchain. NODE_ENV is left unset: agent-host
# doesn't read it, and set to production it makes `npm ci` in the agent's
# repos skip dev dependencies and React's tests fail.
# Debian marks its Python as externally managed; with the root filesystem
# read-only nothing can touch the system packages anyway, so pip may install
# to the user site, which is on the PVC.
ENV HOME=/workspace/.home \
    WORKSPACE=/workspace \
    DISABLE_AUTOUPDATER=1 \
    GOCACHE=/cache/go-build \
    GOMODCACHE=/cache/go-mod \
    GOLANGCI_LINT_CACHE=/cache/golangci-lint \
    npm_config_cache=/cache/npm \
    GOTOOLCHAIN=local \
    PIP_BREAK_SYSTEM_PACKAGES=1 \
    PATH=/workspace/.home/.local/bin:/workspace/.home/go/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

USER 1000:1000
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "--", "/opt/agent-host/entrypoint.sh"]
