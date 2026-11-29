# Build context: the dist directory holding turbine-<ver>-linux-<arch>.tar.gz.
# The image carries the binary the release packages carry; it does not rebuild.
FROM alpine:3.23 AS unpack
ARG VERSION
ARG TARGETARCH
COPY turbine-${VERSION}-linux-${TARGETARCH}.tar.gz /tmp/turbine.tar.gz
RUN mkdir /out && tar -xzf /tmp/turbine.tar.gz -C /out turbine

FROM alpine:3.23
LABEL org.opencontainers.image.source="https://github.com/us3tech/us3"
RUN apk add --no-cache fuse3 ca-certificates \
 && echo user_allow_other >> /etc/fuse.conf
COPY --from=unpack /out/turbine /usr/local/bin/turbine
ENV US3_CONFIG_DIR=/config
VOLUME /config
EXPOSE 8765
ENTRYPOINT ["turbine"]
CMD ["serve", "-no-browser", "-no-tray"]
