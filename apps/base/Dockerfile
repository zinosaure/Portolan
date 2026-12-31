# What every application is shown with: a screen that nobody sees, a window manager that gives all of it to the application, and the program
# that films it for the phone.
FROM golang:1.26-alpine AS agent
WORKDIR /src
COPY agent/ .
RUN test -z "$(gofmt -l . | tee /dev/stderr)" && go vet ./... && go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /agent .

FROM debian:trixie-slim
# The drivers of the graphics cards come from the backports: those of Debian 13 itself copy the pictures of a 3D program four times slower.
RUN echo 'deb http://deb.debian.org/debian trixie-backports main' >/etc/apt/sources.list.d/backports.list \
    && printf 'Package: src:mesa\nPin: release n=trixie-backports\nPin-Priority: 990\n' >/etc/apt/preferences.d/mesa
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates dbus dbus-x11 ffmpeg fonts-dejavu-core fonts-droid-fallback fonts-noto-color-emoji fonts-noto-core \
        intel-media-va-driver libnss-extrausers locales mesa-va-drivers openbox pulseaudio \
        tini x11-utils x11-xserver-utils xclip xkb-data xvfb \
    && rm -rf /var/lib/apt/lists/* \
    && sed -i 's/^# \(en_US.UTF-8\|fr_FR.UTF-8\)/\1/' /etc/locale.gen && locale-gen \
    && sed -i 's/^\(passwd\|group\):.*/& extrausers/' /etc/nsswitch.conf && chmod 1777 /var/lib/extrausers # for the agent to give a name to its account
COPY openbox.xml /etc/portolan/openbox.xml
COPY --from=agent /agent /usr/local/bin/portolan-agent
ENTRYPOINT ["tini", "--", "portolan-agent"]
