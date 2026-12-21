#!/usr/bin/env bash
# 在 Ubuntu 或 WSL 中制作已安装好的 Debian 13 RISC-V 系统盘。
set -euo pipefail
cd "$(dirname "$0")/.."
desktop=false
if [[ ${1:-} == --desktop ]]; then
    desktop=true
    shift
fi
if [[ $# -lt 1 || $# -gt 2 || $1 == -* ]]; then
    echo "用法 $0 [--desktop] 新虚拟机目录 [本地 tar.xz]" >&2
    exit 1
fi
vm=$1
if [[ -e $vm || -L $vm ]]; then
    echo "请指定新目录，已存在 $vm" >&2
    exit 1
fi
mkdir -p -- "$(dirname -- "$vm")"
work=$(mktemp -d "$(dirname -- "$vm")/.debian.XXXXXXXX")
partial=
trap 'rm -rf -- "$work"; if [[ -n $partial ]]; then rm -f -- "$partial"; fi' EXIT
mkdir "$work/vm"

release=20261217-2695
name=debian-13-nocloud-riscv64-$release.tar.xz
archive=${2:-images/$name}
if [[ $# == 1 && ! -e $archive ]]; then
    mkdir -p images
    partial=$(mktemp "images/$name.XXXXXXXX.part")
    curl -fL --retry 3 "https://cloud.debian.org/images/cloud/trixie/$release/$name" -o "$partial"
fi
sha=62a01beb48e5f0fd89fee0f61caa1dc29787f01a1fcd0108a177ee94c9f9132992da9eed01e2897db69117da59f67754a7973975c7048aab4b64879b9568503f
actual=$(sha512sum < "${partial:-$archive}")
if [[ ${actual%% *} != "$sha" ]]; then
    echo "Debian 云盘 SHA-512 校验失败，请检查 $archive" >&2
    exit 1
fi
if [[ -n $partial ]]; then
    mv -nT -- "$partial" "$archive"
    [[ ! -e $partial ]]
fi
# 合并小块写入并跳过全零块，避免在 WSL 挂载的 Windows 盘上逐块写入 3 GiB。
tar -xOJf "$archive" disk.raw | dd of="$work/vm/system.img" bs=4M iflag=fullblock conv=sparse status=none

devices=
media=
if $desktop; then
    bash tools/prepare-desktop.sh --debian "$work/vm"
    devices='
  "display": {"gpu": "virtio-gpu", "renderer": "webgl2", "width": 1280, "height": 720, "mode_hz": 60, "refresh_hz": 30},
  "sound": {"microphone": false},'
    media=', {"file": "desktop.img", "read_only": true}'
fi
cat > "$work/vm/config.json" <<EOF
{
  "cores": 1,
  "threads_per_core": 1,
  "memory_mib": 3072,
  "jit": true,$devices
  "disks": [{"file": "system.img"}$media]
}
EOF
mv -nT -- "$work/vm" "$vm"
[[ ! -d "$work/vm" ]]
echo "Debian 13 已保存到 $vm，运行 go run . \"$vm\" 启动。"
if $desktop; then
    echo "在串口以 root 登录，用 adduser desktop 创建桌面账户，再执行下面的命令。"
    echo 'mount -o ro LABEL=debian-desktop /mnt && bash /mnt/install-desktop.sh && umount /mnt && poweroff'
    echo "关机后从 config.json 的 disks 移除 desktop.img，再启动即可。"
fi
