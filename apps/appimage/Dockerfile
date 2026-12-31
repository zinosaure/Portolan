# Programs that come as an AppImage, a single file that holds all of it. The app of the phone puts them in /data/program.
ARG BASE=portolan-apps-base
FROM ${BASE}
# What these files expect to find around them, and do not bring.
RUN apt-get update && apt-get install -y --no-install-recommends file libasound2t64 libegl1 libfontconfig1 libfuse2t64 libgl1 libgl1-mesa-dri libglib2.0-0t64 libgpg-error0 \
        libgtk-3-0t64 libnss3 libopengl0 libsm6 libwayland-client0 libwayland-cursor0 libwayland-egl1 libxcb-cursor0 libxcb-icccm4 libxcb-image0 \
        libxcb-keysyms1 libxcb-randr0 libxcb-render-util0 libxcb-shape0 libxcb-xinerama0 libxcb-xkb1 libxcomposite1 libxdamage1 libxkbcommon-x11-0 \
        libxrandr2 libxss1 libxtst6 \
    && rm -rf /var/lib/apt/lists/*
COPY begin.sh /usr/local/bin/portolan-appimage
# Those made with Electron, or with the browser of Qt, lock themselves in a sandbox that needs rights a container should not have: they would stop at once.
ENV ELECTRON_DISABLE_SANDBOX=1 QTWEBENGINE_DISABLE_SANDBOX=1
ENV APP_NAME=AppImages APP_HOLDS=appimage APP_FOLDER=/data/program APP_COMMAND=portolan-appimage
