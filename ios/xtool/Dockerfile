# SPDX-License-Identifier: GPL-3.0-or-later
# Swift 6.4 and xtool (https://github.com/xtool-org/xtool) for working on the iPhone app without a Mac, on any
# Linux or WSL (Swift 6.4 needs Ubuntu 22.04 or newer; the container doesn't mind the host's version).
#   docker build -t orbit-xtool ios/xtool
#   docker run --rm -v "$PWD":/src orbit-xtool bash -c 'cd ios && swift test'    # the app's core tests
# Building and installing the whole app with xtool also needs Xcode's iOS SDK (`xtool setup` with Xcode.xip) and
# an Apple account; there is no iOS Simulator off a Mac.
FROM swift:6.4-noble
ARG XTOOL_VERSION=1.24.0
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      curl ca-certificates usbmuxd libimobiledevice-utils libfuse2 unzip zstd xz-utils \
    && rm -rf /var/lib/apt/lists/*
RUN arch="$(uname -m)" && cd /opt \
    && curl -fL "https://github.com/xtool-org/xtool/releases/download/${XTOOL_VERSION}/xtool-${arch}.AppImage" -o xtool.AppImage \
    && chmod +x xtool.AppImage && ./xtool.AppImage --appimage-extract >/dev/null \
    && mv squashfs-root xtool && rm xtool.AppImage \
    && ln -s /opt/xtool/AppRun /usr/local/bin/xtool
WORKDIR /src
