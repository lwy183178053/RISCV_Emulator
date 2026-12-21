#!/usr/bin/env bash
# 在 Ubuntu 或 WSL 里运行一次。只准备固件和安装介质，不接触系统盘。
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# > 1 )) || [[ -n "${1:-}" && "$1" != --firmware-only ]]; then
    echo "用法：bash tools/prepare-uboot.sh [--firmware-only]" >&2
    exit 2
fi
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

archive=opensbi-1.9-rv-bin.tar.xz
image=ubuntu-22.04.5-live-server-riscv64.img.gz
media=jammy-live-server-riscv64.raw
deb=u-boot-qemu_2025.01-3+deb13u1_all.deb

# 已经下载的压缩包直接复用。下载中断或校验失败时不发布未完成文件。
download() {
    local dir=$1 name=$2 url=$3
    if [[ ! -f "$dir/$name" ]]; then
        curl -fL --retry 3 "$url/$name" -o "$work/$name"
        grep -F "$name" "$dir/SHA256SUMS" | (cd "$work" && sha256sum -c -)
        mv -n "$work/$name" "$dir/"
    else
        (cd "$dir" && grep -F "$name" SHA256SUMS | sha256sum -c -)
    fi
}

if [[ ! -f firmware/fw_dynamic.bin ]]; then
    download firmware "$archive" https://github.com/riscv-software-src/opensbi/releases/download/v1.9
    tar -xOJf "firmware/$archive" opensbi-1.9-rv-bin/share/opensbi/lp64/generic/firmware/fw_dynamic.bin > "$work/fw_dynamic.bin"
    mv -n "$work/fw_dynamic.bin" firmware/
fi
if [[ ! -f firmware/u-boot.bin ]]; then
    curl -fL --retry 3 "https://deb.debian.org/debian/pool/main/u/u-boot/$deb" -o "$work/u-boot.deb"
    echo "a3751b5d36a411457b2e7a2834cdce0e5d40493e6588a65d51c5603740a0c71c  $work/u-boot.deb" | sha256sum -c -
    dpkg-deb -x "$work/u-boot.deb" "$work"
    mv -n "$work/usr/lib/u-boot/qemu-riscv64_smode/u-boot.bin" firmware/
fi
sha256sum -c <<EOF
c53d58aa9ab17f95fa1af159f0bf05fad5c5622ebc0f1084463435fa6e5752b6  firmware/fw_dynamic.bin
a1a4a1da90a289f590cf87afd8d52d694f0c617bb79d1a2b86c06a7815d882d1  firmware/u-boot.bin
EOF
if [[ ${1:-} == --firmware-only ]]; then
    exit 0
fi

if [[ ! -f "images/$media" ]]; then
    download images "$image" https://cdimage.ubuntu.com/releases/jammy/release
    gzip -dc "images/$image" > "$work/$media"
    mv -n "$work/$media" images/
fi

sha256sum -c <<EOF
8b22f6e0f589ee1d667aa57c0dc661bf6e6e27b417b1d42dc4bb048d673189e5  images/$media
EOF
echo "准备完成。新机器可用 go run . -autoinstall vms/lab 自动安装。"
echo "手动安装可用 go run . vms/manual images/$media"
