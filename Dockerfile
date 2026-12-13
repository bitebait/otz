# SPDX-License-Identifier: GPL-3.0-or-later
FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS builder

WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download

COPY Makefile ./
COPY cmd ./cmd
COPY internal ./internal
ARG OTZ_VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" make build-stripped BIN=/out/otz VERSION="$OTZ_VERSION" \
    && install -d -o 65532 -g 65532 /out/state /out/state/logs

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /out/otz /usr/local/bin/otz
COPY --from=builder --chown=65532:65532 /out/state /data
COPY LICENSE NOTICE /usr/share/licenses/otz/

WORKDIR /data
USER 65532:65532
EXPOSE 7171 7172

ENTRYPOINT ["/usr/local/bin/otz"]
CMD ["--config=/data/config.lua"]
