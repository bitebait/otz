# SPDX-License-Identifier: GPL-3.0-or-later
FROM golang:1.27@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS builder

WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download

COPY Makefile ./
COPY cmd ./cmd
COPY internal ./internal
ARG OTZ_VERSION=dev
RUN GOOS=linux make build-stripped BIN=/out/otz VERSION="$OTZ_VERSION" \
    && install -d -o 65532 -g 65532 /out/state /out/state/logs

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /out/otz /usr/local/bin/otz
COPY --from=builder --chown=65532:65532 /out/state /data

WORKDIR /data
USER 65532:65532
EXPOSE 7171 7172

ENTRYPOINT ["/usr/local/bin/otz"]
CMD ["--config=/data/config.lua"]
