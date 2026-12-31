# Visual Studio Code, from the packages of Microsoft: their licence, not that of Portolan, applies to it (https://code.visualstudio.com/license).
# It is downloaded when you build this image, and never given out with Portolan.
ARG BASE=portolan-apps-base
FROM ${BASE}
RUN apt-get update && apt-get install -y --no-install-recommends curl git gpg less openssh-client \
    && curl -fsSL https://packages.microsoft.com/keys/microsoft.asc | gpg --dearmor -o /usr/share/keyrings/microsoft.gpg \
    && echo "deb [arch=amd64 signed-by=/usr/share/keyrings/microsoft.gpg] https://packages.microsoft.com/repos/code stable main" >/etc/apt/sources.list.d/code.list \
    && apt-get update && apt-get install -y --no-install-recommends code libasound2t64 \
    && rm -rf /var/lib/apt/lists/*
COPY begin.sh /usr/local/bin/portolan-vscode
ENV APP_NAME="VS Code" APP_KIND=code APP_COMMAND=portolan-vscode
