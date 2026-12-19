#!/bin/sh
export PATH=/bin
busybox mount -t devtmpfs devtmpfs /dev
busybox mount -t proc proc /proc
busybox mount -t sysfs sysfs /sys
busybox --install -s /bin
echo "BusyBox in RAM. Type exit to shut down."
setsid cttyhack sh -i
poweroff -f
