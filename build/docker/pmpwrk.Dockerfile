# Build context: the dist directory holding pmpwrk-<ver>-linux-<arch>.tar.gz.
# The image carries the binary the release packages carry; it does not rebuild.
FROM alpine:3.23 AS unpack
ARG VERSION
ARG TARGETARCH
COPY pmpwrk-${VERSION}-linux-${TARGETARCH}.tar.gz /tmp/pmpwrk.tar.gz
RUN mkdir /out && tar -xzf /tmp/pmpwrk.tar.gz -C /out pmpwrk

FROM alpine:3.23
LABEL org.opencontainers.image.source="https://github.com/us3tech/us3"
RUN apk add --no-cache ca-certificates
COPY --from=unpack /out/pmpwrk /usr/local/bin/pmpwrk
ENV US3_CONFIG_DIR=/config
VOLUME /config
EXPOSE 8666
ENTRYPOINT ["pmpwrk"]
CMD ["serve", "-no-browser"]
