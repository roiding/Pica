# Isolated Linux test image for Pica's remote heavy suites. The launcher
# builds it from a clean checkout and labels it with the runner SHA.
FROM golang:1.27.5 AS go
FROM node:24.24.0-trixie-slim AS node
FROM oven/bun:1.4.2 AS bun

FROM debian:trixie-slim

ARG DEBIAN_FRONTEND=noninteractive
ARG PICA_RUNNER_SHA
LABEL org.pica.runner-sha="${PICA_RUNNER_SHA}"

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        ffmpeg \
        fonts-dejavu-core \
        fonts-liberation \
        fonts-noto-cjk \
        fonts-noto-color-emoji \
        gcc \
        git \
        libatomic1 \
        libc6-dev \
        libstdc++6 \
        procps \
        python3 \
        tzdata \
        zsh \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun

RUN ln -sf ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -sf ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && ln -sf /usr/local/bin/bun /usr/local/bin/bunx

ENV PATH="/usr/local/go/bin:${PATH}" \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    HOME=/home/pica \
    XDG_CONFIG_HOME=/home/pica/.config \
    XDG_CACHE_HOME=/home/pica/.cache \
    XDG_DATA_HOME=/home/pica/.local/share \
    XDG_STATE_HOME=/home/pica/.local/state \
    GOCACHE=/cache/go-build \
    GOMODCACHE=/cache/go-mod \
    GOTMPDIR=/tmp \
    GOTOOLCHAIN=local \
    GOPROXY=https://proxy.golang.org,direct \
    PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers \
    NODE_PATH=/opt/pica-test/node_modules \
    NPM_CONFIG_UPDATE_NOTIFIER=false

WORKDIR /opt/pica-test
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund \
    && /opt/pica-test/node_modules/.bin/playwright install --with-deps chromium webkit \
    && chmod -R a+rX /opt/pica-test /opt/pw-browsers \
    && rm -rf /var/lib/apt/lists/* /root/.npm /var/cache/apt/archives/*.deb

RUN groupadd --gid 10001 pica \
    && useradd --uid 10001 --gid pica --create-home --home-dir /home/pica --shell /bin/bash pica \
    && mkdir -p /work /logs /cache/go-build /cache/go-mod \
    && chown -R pica:pica /home/pica /work /logs /cache

COPY entrypoint.sh /usr/local/bin/pica-test
RUN chmod 0755 /usr/local/bin/pica-test

USER pica
WORKDIR /work
ENTRYPOINT ["/usr/local/bin/pica-test"]
