#!/bin/sh
# 快速学习模式。在这个本地虚拟机中用串口作为控制终端。
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mount -t tmpfs tmpfs /run
mount -t tmpfs tmpfs /tmp
mkdir -p /dev/pts /dev/shm
mount -t devpts devpts /dev/pts
mount -t tmpfs tmpfs /dev/shm
hostname rv64
export HOME=/root TERM=vt100 PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
cd /root
echo "Ubuntu serial console. Type exit to shut down."
setsid -c /bin/bash --noprofile --norc -i </dev/ttyS0 >/dev/ttyS0 2>&1
sync
if grep -q ' / ext4 rw,' /proc/mounts; then
    mount -o remount,ro /
fi
exec /sbin/poweroff -dff
