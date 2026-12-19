#!/usr/bin/env bash
# 在 Linux 或 WSL 中制作一次。保留 Ubuntu 原盘，不挂载宿主机分区。
set -euo pipefail
cd "$(dirname "$0")/.."
image=ubuntu-22.04.5-live-server-riscv64.img.gz
archive=opensbi-1.9-rv-bin.tar.xz
for cmd in unsquashfs debugfs mke2fs gzip sha256sum tar; do
    command -v "$cmd" >/dev/null || { echo "缺少 $cmd" >&2; exit 1; }
done
if (( EUID != 0 )); then
    echo "请在 Linux 或 WSL 里以 root 运行，以保留 Ubuntu 文件的属主和权限。" >&2
    exit 1
fi
if [[ -e images/ubuntu.img || -e images/ubuntu.img.part ]]; then
    echo "已存在 images/ubuntu.img 或其 .part 临时文件，保留文件并退出。" >&2
    exit 1
fi

# 校验固定版本，后面的分区偏移只适用于这个镜像。
(cd images && grep -F "$image" SHA256SUMS | sha256sum -c -)
(cd firmware && sha256sum -c SHA256SUMS)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
tar -xJf "firmware/$archive" -C "$work" --strip-components=6 \
    opensbi-1.9-rv-bin/share/opensbi/lp64/generic/firmware/{fw_jump,fw_dynamic}.bin

# GPT 第 2 分区 Live Media 从扇区 258048 开始，正好是 126 MiB。
gzip -dc "images/$image" | dd bs=1M skip=126 iflag=fullblock of="$work/media" status=none
extract() {
    debugfs -R "dump /casper/$1 $work/$2" "$work/media"
    test -s "$work/$2"
}
# 可选的无盘实验。静态 BusyBox 来自同一安装介质的标准服务器层。
if command -v cpio >/dev/null; then
    extract ubuntu-server-minimal.ubuntu-server.squashfs extra
    unsquashfs -no-progress -d "$work/extra-root" "$work/extra" usr/bin/busybox
    mkdir -p "$work/ramfs"/{bin,proc,sys,dev,tmp}
    install -m 755 "$work/extra-root/usr/bin/busybox" "$work/ramfs/bin/"
    install -m 755 tools/busybox-init.sh "$work/ramfs/init"
    ln -s busybox "$work/ramfs/bin/sh"
    mknod "$work/ramfs/dev/console" c 5 1
    (cd "$work/ramfs" && find . -print0 | cpio --null -o -H newc) > images/busybox.cpio
fi

extract vmlinux Image
extract ubuntu-server-minimal.squashfs base
extract ubuntu-server-minimal.ubuntu-server.installer.generic.squashfs generic
unsquashfs -no-progress -d "$work/root" "$work/base"
unsquashfs -no-progress -d "$work/kernel" "$work/generic" usr/lib/modules boot/config-6.8.0-41-generic
cp -a "$work/kernel/usr/lib/modules" "$work/root/usr/lib/"
cp -a "$work/kernel/boot/." "$work/root/boot/"
install -m 755 tools/ubuntu-shell.sh "$work/root/usr/local/sbin/rv-shell"
echo 'rv64' > "$work/root/etc/hostname"
printf '127.0.0.1 localhost rv64\n::1 localhost\n' > "$work/root/etc/hosts"
echo '/dev/vda / ext4 defaults 0 1' > "$work/root/etc/fstab"
mke2fs -q -t ext4 -L ubuntu -d "$work/root" -F "$work/disk" 2048M

cp "$work"/fw_*.bin firmware/
cp "$work/Image" images/ubuntu-Image
cp --sparse=always "$work/disk" images/ubuntu.img.part
mv -n images/ubuntu.img.part images/ubuntu.img
echo "已准备好 Ubuntu。回到项目根目录执行 go run . -ubuntu"
