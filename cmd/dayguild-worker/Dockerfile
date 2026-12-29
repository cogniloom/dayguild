FROM golang:1.26-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor/modules.txt vendor/
COPY vendor/golang.org vendor/golang.org/
COPY cmd/dayguild-worker/ cmd/dayguild-worker/
COPY cmd/dayguild-host/ cmd/dayguild-host/
COPY internal/codex/ internal/codex/
COPY internal/winutil/ internal/winutil/
COPY internal/studio/ internal/studio/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /worker ./cmd/dayguild-worker

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /host ./cmd/dayguild-host

FROM node:24-trixie-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
RUN npm install --global --no-audit --no-fund @openai/codex@0.180.0 && \
    codex --version && mkdir -p /state && chown node:node /state && chmod 0700 /state
FROM runtime AS host
COPY --from=build /host /usr/local/bin/dayguild-host
ENV DAYGUILD_HOST_TOKEN_FILE=/run/secrets/host
USER 0:0
ENTRYPOINT ["/usr/local/bin/dayguild-host"]

FROM runtime AS worker
COPY --from=build /worker /usr/local/bin/dayguild-worker
USER node
ENV DAYGUILD_CONTAINER=1 DAYGUILD_STATE=/state DAYGUILD_TOKEN_FILE=/run/secrets/pairing
WORKDIR /state
ENTRYPOINT ["/usr/local/bin/dayguild-worker"]
