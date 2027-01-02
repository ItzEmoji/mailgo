# The build stage always runs on the platform of the builder and cross-compiles.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG MAILGO_BUILD_VERSION=dev
ARG MAILGO_BUILD_COMMIT=unknown
ARG MAILGO_BUILD_DATE
ARG MAILGO_BUILD_NUMBER=unknown
RUN go run ./scripts/build "$TARGETOS/$TARGETARCH" \
 && mv "out/mailgo_${TARGETOS}_${TARGETARCH}" /mailgo \
 && mkdir /data

FROM scratch
ARG MAILGO_BUILD_VERSION=dev
ARG MAILGO_BUILD_COMMIT=unknown
LABEL org.opencontainers.image.title="mailgo" \
      org.opencontainers.image.description="Mail server for local email testing" \
      org.opencontainers.image.source="https://github.com/ItzEmoji/mailgo" \
      org.opencontainers.image.version="$MAILGO_BUILD_VERSION" \
      org.opencontainers.image.revision="$MAILGO_BUILD_COMMIT" \
      org.opencontainers.image.licenses="GPL-3.0-only"
COPY --from=build /mailgo /usr/bin/mailgo
COPY LICENSE /LICENSE
# A new named volume takes over the owner of this directory.
COPY --from=build --chown=65532:65532 /data /data

# Connections into a container never come from loopback. Publish the ports on
# 127.0.0.1 only, then the passwords do not leave your computer.
ENV MAILGO_HTTP_ADDR=0.0.0.0:8080 \
    MAILGO_SMTP_ADDR=0.0.0.0:1025 \
    MAILGO_IMAP_ADDR=0.0.0.0:1143 \
    MAILGO_DATA_DIR=/data \
    MAILGO_ALLOW_INSECURE_AUTH=true
USER 65532:65532
VOLUME /data
EXPOSE 8080 1025 1143
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --start-interval=1s CMD ["/usr/bin/mailgo", "healthcheck"]
ENTRYPOINT ["/usr/bin/mailgo"]
CMD ["serve"]
