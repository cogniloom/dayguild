FROM node:24-trixie-slim AS web
WORKDIR /src
RUN npm install --global --ignore-scripts --no-audit --no-fund typescript@5.9.3
COPY web ./web
RUN tsc -p web

FROM web AS web-test
COPY tests/frontend ./tests/frontend
COPY marketing/index.html ./marketing/index.html
RUN node --test tests/frontend/*.test.mjs web/tests/*.test.mjs

FROM golang:1.26-trixie AS build
WORKDIR /src
RUN apt-get update && apt-get install -y --no-install-recommends libssl-dev && rm -rf /var/lib/apt/lists/*
COPY vendor/sqlcipher ./vendor/sqlcipher
COPY scripts/build-sqlcipher.sh ./scripts/
RUN sh scripts/build-sqlcipher.sh /cipher
ENV CGO_ENABLED=1 CGO_CFLAGS="-I/cipher" CGO_LDFLAGS="-L/cipher -lsqlite3 -lcrypto -lm -ldl -lpthread"
COPY go.mod go.sum ./
COPY vendor/modules.txt ./vendor/
COPY vendor/golang.org ./vendor/golang.org
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web /src/web ./web
ARG DAYGUILD_VERSION
RUN go build -mod=vendor -trimpath -ldflags="-s -w ${DAYGUILD_VERSION:+-X github.com/cogniloom/dayguild/internal/core.Version=$DAYGUILD_VERSION}" -o /bin/dayguild ./cmd/strata

FROM build AS go-test
COPY scripts/package-unreal-linux.py ./scripts/
RUN DAYGUILD_TEST_CIPHER=1 go test -mod=vendor -count=1 ./...

FROM debian:trixie-slim AS app
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates libssl3t64 curl \
    && rm -rf /var/lib/apt/lists/* && install -d -m 0700 -o 10001 -g 10001 /data
COPY --from=build /bin/dayguild /bin/dayguild
COPY vendor/sqlcipher/LICENSE /usr/share/doc/sqlcipher/LICENSE
COPY LICENSE THIRD_PARTY_NOTICES.md licenses/Strata-MIT.txt /usr/share/doc/dayguild/
USER 10001:10001
ENV STRATA_DATA_DIR=/data STRATA_LISTEN=0.0.0.0:7080
EXPOSE 7080
HEALTHCHECK --interval=10s --timeout=4s --retries=4 CMD curl --fail --silent http://127.0.0.1:7080/healthz >/dev/null || exit 1
ENTRYPOINT ["/bin/dayguild"]
