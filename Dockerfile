# The builder tag follows the go line in go.mod. The image sets GOTOOLCHAIN=local,
# so a build with an older tag than go.mod fails instead of downloading a toolchain.
FROM golang:1.27.5-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY main.go ./
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X 'main.version=${VERSION}' -X 'main.commit=${COMMIT}' -X 'main.buildDate=${BUILD_DATE}'" -o /btk-sorgu .

FROM alpine:3.25
COPY LICENSE /usr/share/licenses/btk-sorgu-go/LICENSE
COPY --from=build /btk-sorgu /usr/local/bin/btk-sorgu
WORKDIR /app
USER nobody
ENV PORT=8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD wget -q -O /dev/null "http://127.0.0.1:${PORT}/health" || exit 1
ENTRYPOINT ["/usr/local/bin/btk-sorgu"]
