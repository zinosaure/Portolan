# Programs made for Windows, shown through Wine. The app of the phone puts them in /data/program.
# When there is a Proton in /data/proton, its Wine takes over, with what turns the 3D of Windows into that of Linux.
ARG BASE=portolan-apps-base
FROM debian:trixie-slim AS layer
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev libvulkan-dev
COPY nowait.c /
RUN gcc -Wall -Wextra -Werror -O2 -shared -fPIC -fvisibility=hidden -o /nowait.so /nowait.c

FROM ${BASE}
RUN apt-get update && apt-get install -y --no-install-recommends fonts-wine libvulkan1 mesa-vulkan-drivers wine wine64 && rm -rf /var/lib/apt/lists/*
COPY --from=layer /nowait.so /usr/local/lib/libportolan-nowait.so
COPY nowait.json /etc/vulkan/implicit_layer.d/portolan.json
COPY begin.sh /usr/local/bin/portolan-wine
# No question about .NET or web pages when it begins, and nothing in the journal about what Wine does not know. The card draws, but the screen is in
# memory: its pictures are copied there.
ENV WINEDEBUG=-all WINEDLLOVERRIDES=mscoree,mshtml= DXVK_LOG_LEVEL=none VKD3D_DEBUG=none MESA_VK_WSI_DEBUG=sw APP_REPAINT=on \
    APP_NAME=Windows APP_HOLDS=windows APP_FOLDER=/data/program APP_COMMAND=portolan-wine
