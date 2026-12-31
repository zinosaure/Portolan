# Android build and test tools. The SDK, the Gradle cache and the emulator live in volumes
# (docker-compose.yaml), so nothing is installed on the host.
FROM alpine:latest AS sevenzip
# The same as in ../server/Dockerfile: the server under test extracts archives with it.
ADD --checksum=sha256:8ea0fc8a135e7b848e80a4116fe22dff56c8c4518dde1f43cce67f4e340b437a https://www.7-zip.org/a/7z2601-linux-x64.tar.xz /7zip.tar.xz
RUN apk add --no-cache xz && xz -dc /7zip.tar.xz | tar -x -C / 7zzs

# As recent as the server's own image: FFmpeg before 6 cannot be handed an open file.
FROM debian:trixie-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        openjdk-21-jdk-headless curl unzip ca-certificates python3 ffmpeg \
        libpulse0 libnss3 libxcomposite1 libxcursor1 libxi6 libxtst6 libasound2t64 \
        openssh-server vim-tiny \
        wireguard-tools iproute2 iptables tcpdump \
        qrencode libgl1 libglu1-mesa libxkbfile1 libsm6 libice6 \
    && rm -rf /var/lib/apt/lists/*

ENV JAVA_HOME=/usr/lib/jvm/java-21-openjdk-amd64 ANDROID_HOME=/sdk GRADLE_USER_HOME=/gradle

ARG GRADLE_VERSION=9.6.1
RUN curl -fsSL "https://services.gradle.org/distributions/gradle-${GRADLE_VERSION}-bin.zip" -o /tmp/g.zip \
    && unzip -q /tmp/g.zip -d /opt && mv /opt/gradle-* /opt/gradle && rm /tmp/g.zip

ENV PATH="/opt/gradle/bin:/sdk/cmdline-tools/latest/bin:/sdk/platform-tools:/sdk/emulator:${PATH}"

COPY --from=sevenzip /7zzs /usr/local/bin/7zz
COPY sdk.sh /usr/local/bin/sdk.sh
WORKDIR /workspace
