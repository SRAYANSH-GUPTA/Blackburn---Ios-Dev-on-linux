FROM ubuntu:24.04

ENV DEBIAN_FRONTEND=noninteractive \
    RUSTUP_HOME=/opt/rustup \
    CARGO_HOME=/opt/cargo \
    PATH=/opt/cargo/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential git curl ca-certificates pkg-config python3 python3-venv ninja-build \
    flex bison bzip2 cmake binutils clang libglib2.0-dev libpixman-1-dev libslirp-dev \
    zlib1g-dev libfdt-dev libpipewire-0.3-dev libpulse-dev libasound2-dev libusb-1.0-0-dev \
    libgnutls28-dev libvulkan-dev vulkan-tools \
    libx11-dev libxext-dev libxrandr-dev libxcursor-dev libxi-dev libxfixes-dev libxss-dev \
    libxtst-dev libxkbcommon-dev libwayland-dev libdecor-0-dev libegl-dev libgl-dev \
    libdrm-dev libgbm-dev libdbus-1-dev libudev-dev libgtk-3-dev \
    mesa-vulkan-drivers libvulkan1 libwayland-client0 libxkbcommon0 libegl1 libgl1 \
    libdrm2 libgbm1 libglib2.0-0 libpixman-1-0 libslirp0 libpipewire-0.3-0 \
    libpulse0 libasound2 libusb-1.0-0 libgnutls30 libgtk-3-0 \
    openssh-client passt iproute2 \
    && rm -rf /var/lib/apt/lists/*

RUN curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y --no-modify-path --default-toolchain none \
    && rustup toolchain install nightly-2026-11-03 --profile minimal --component rustfmt --component clippy

WORKDIR /work
CMD ["sleep", "infinity"]
