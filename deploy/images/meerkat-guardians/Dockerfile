FROM --platform=$BUILDPLATFORM golang:latest AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY packages/ packages/
COPY services/guardians/ services/guardians/
WORKDIR /src/services/guardians
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOWORK=off \
    go build -trimpath -o /out/meerkat-guardians ./cmd/meerkat-guardians

FROM mikefarah/yq:latest AS yq

FROM debian:stable-slim
ARG TARGETARCH
RUN apt-get update \
    && apt-get install -y --no-install-recommends bash ca-certificates curl gh git libgcc-s1 libstdc++6 procps \
    && rm -rf /var/lib/apt/lists/*
RUN case "$TARGETARCH" in \
        amd64) asset=omp-linux-x64 ;; \
        arm64) asset=omp-linux-arm64 ;; \
        *) echo "no omp build for $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && cd /tmp \
    && curl -fsSLO "https://github.com/can1357/oh-my-pi/releases/latest/download/$asset" \
    && curl -fsSLO https://github.com/can1357/oh-my-pi/releases/latest/download/SHA256SUMS.txt \
    && grep " $asset\$" SHA256SUMS.txt | sha256sum -c - \
    && install -m 0755 "$asset" /usr/local/bin/omp \
    && rm "$asset" SHA256SUMS.txt
RUN curl -fsSL -o /tmp/agy-install.sh https://antigravity.google/cli/install.sh \
    && bash /tmp/agy-install.sh --dir /usr/local/bin \
    && rm /tmp/agy-install.sh \
    && test -x /usr/local/bin/agy
COPY --from=yq /usr/bin/yq /usr/local/bin/yq
RUN git config --system credential.https://github.com.helper '!gh auth git-credential'
COPY --from=build /out/meerkat-guardians /usr/local/bin/meerkat-guardians
COPY services/guardians/plugin/ /opt/meerkat-guardians/plugin/
COPY --chmod=0755 scripts/prepare-omp-dir.sh /opt/meerkat-guardians/scripts/prepare-omp-dir.sh
COPY --chmod=0755 deploy/images/meerkat-guardians/entrypoint.sh /usr/local/bin/meerkat-entrypoint
WORKDIR /var/lib/meerkat-guardians
EXPOSE 7410
ENTRYPOINT ["/usr/local/bin/meerkat-entrypoint"]
