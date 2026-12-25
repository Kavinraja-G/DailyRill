# The build stages run on the build machine; Go cross-compiles for the target.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
ARG WEB=1
WORKDIR /src
COPY api/ api/
COPY web/ web/
# WEB=0 builds a server without the web app.
RUN if [ "$WEB" != 0 ]; then cd web && npm ci && npm run build; fi

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/
COPY --from=web /src/web/dist/ web/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
	go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/dailyrill ./cmd/dailyrill
RUN mkdir /out/data

# Includes CA certificates; runs as user 65532. No RUN here, so no emulation is needed.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/dailyrill /usr/local/bin/dailyrill
# A new named volume takes over this folder's owner.
COPY --from=build --chown=65532:65532 /out/data /data
# SQLite writes temporary files; keeping them in /data works with a read-only root.
# The rest of the file system may be read-only.
ENV DAILYRILL_DATA_DIR=/data SQLITE_TMPDIR=/data TMPDIR=/data
WORKDIR /data
USER 65532:65532
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=10s --start-period=30s --start-interval=2s CMD ["dailyrill", "healthcheck"]
ENTRYPOINT ["dailyrill"]
CMD ["serve"]
