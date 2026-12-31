# docker build --target test runs every test. Without a target: the image of the server.
FROM golang:1.26-alpine AS source
WORKDIR /src
# The official 7-Zip: the one of Alpine cannot read RAR.
ADD --checksum=sha256:8ea0fc8a135e7b848e80a4116fe22dff56c8c4518dde1f43cce67f4e340b437a https://www.7-zip.org/a/7z2601-linux-x64.tar.xz /7zip.tar.xz
RUN apk add --no-cache xz && xz -dc /7zip.tar.xz | tar -x -O 7zzs >/usr/local/bin/7zz && chmod 755 /usr/local/bin/7zz
COPY . .

FROM source AS test
RUN apk add --no-cache gcc musl-dev ffmpeg libqrencode-tools python3 deno
# As anyone but root, for whom no folder is ever read-only.
RUN adduser -D tester && chown -R tester /src
USER tester
RUN test -z "$(gofmt -l . | tee /dev/stderr)" && go vet ./... && go vet -tags testsites ./... && CGO_ENABLED=1 go test -race ./...

FROM source AS build
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.release=${VERSION}" -o /portolan .

FROM alpine:latest
# libqrencode-tools draws the codes that phones scan.
# ffmpeg converts videos, on the graphics card when /dev/dri is given (Mesa's VA-API driver).
# yt-dlp, which the server only fetches when PORTOLAN_SITES is on, runs on python3; it needs deno for YouTube.
RUN apk add --no-cache ca-certificates libqrencode-tools ffmpeg mesa-va-gallium python3 deno
COPY --from=build /portolan /usr/local/bin/portolan
COPY --from=build /usr/local/bin/7zz /usr/local/bin/7zz
# The app and its description, when release.sh has put them there: phones are offered the version that goes with the server.
COPY app /usr/share/portolan
# The garbage collector works harder before the container runs out of memory (mem_limit in docker-compose.yaml).
ENV GOMEMLIMIT=500MiB
# Never root. docker-compose.yaml says which account, the owner of the folders.
USER 1000:1000
EXPOSE 8096 8097
HEALTHCHECK --interval=1m --timeout=5s CMD wget -q -O /dev/null http://127.0.0.1:8096/healthz
ENTRYPOINT ["portolan"]
CMD ["serve"]
