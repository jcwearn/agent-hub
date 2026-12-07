# The session image: agent-host and the tools the agent works with. One pod
# per thread runs it (internal/sessions renders the pod), as uid 1000 with a
# read-only root filesystem: HOME and the workspace are on the thread's PVC,
# and /tmp is an emptyDir.
#
# Base images are pinned by digest; Renovate bumps them, and the npm
# dependencies, but not gh or kubectl, whose checksums it cannot update: bump
# GH_VERSION with both checksums from the release's gh_<version>_checksums.txt,
# and KUBECTL_VERSION (the cluster's minor) with both from
# https://dl.k8s.io/release/v<version>/bin/linux/<arch>/kubectl.sha256.

FROM node:26-slim@sha256:0266f6c9d930c7e62881a56f737231ea23fc02b0e96703da0784a09032f71389 AS tools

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

FROM node:26-slim@sha256:0266f6c9d930c7e62881a56f737231ea23fc02b0e96703da0784a09032f71389

# tini as PID 1: Node reaps nothing, so a killed tool process would otherwise
# stay a zombie.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates git jq ripgrep tini \
 && rm -rf /var/lib/apt/lists/*

COPY --from=tools /usr/local/bin/gh /usr/local/bin/kubectl /usr/local/bin/

WORKDIR /opt/agent-host
COPY package.json package-lock.json ./
# Installs the SDK's native Claude binary for this architecture now, so pods
# don't download it on every start.
RUN npm ci --omit=dev --no-audit --no-fund && npm cache clean --force
COPY entrypoint.sh ./
COPY src/ src/

ENV HOME=/workspace/.home \
    WORKSPACE=/workspace \
    DISABLE_AUTOUPDATER=1 \
    NODE_ENV=production

USER 1000:1000
WORKDIR /workspace

ENTRYPOINT ["/usr/bin/tini", "--", "/opt/agent-host/entrypoint.sh"]
