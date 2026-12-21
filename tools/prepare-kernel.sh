#!/usr/bin/env bash
# 没有网卡时，用一块只读数据盘把 Ubuntu 签名仓库中的内核和模块带进客机。
set -euo pipefail
cd "$(dirname "$0")/.."
vm=${1:-vms/ubuntu}
suite=jammy-updates
meta=linux-image-generic
case "${2:-}" in
    '') ;;
    --noble-6.17)
        suite=noble-updates
        meta=linux-image-generic-6.17
        echo '将下载 Ubuntu 24.04 的内核。用于 22.04 时建议先在独立副本验证。'
        ;;
    *) echo "用法 $0 虚拟机目录 [--noble-6.17]" >&2; exit 1 ;;
esac
source tools/apt-media.sh
prepare_apt_media "$vm" kernel-update.img
echo "deb [arch=riscv64 signed-by=$key] $mirror $suite main" > sources.list
apt-get update
abi=$(apt-cache depends "$meta" | awk '/linux-image-[0-9]/ {sub("linux-image-", "", $NF); print $NF}')
[[ "$abi" == *-generic ]]
(cd packages && apt-get download "linux-image-$abi" "linux-modules-$abi")
mke2fs -q -t ext4 -L kernel-update -d packages -F update.img 256M
mv -nT update.img "$out"
[[ ! -e update.img ]]
echo "内核 $abi 和模块已保存到 $out"
echo '请在该机 config.json 的 disks 末尾添加 {"file":"kernel-update.img","read_only":true}'
