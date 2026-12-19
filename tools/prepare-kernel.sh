#!/usr/bin/env bash
# 没有网卡时，用一块只读数据盘把 Ubuntu 签名仓库中的内核和模块带进客机。
set -euo pipefail
cd "$(dirname "$0")/.."
vm=${1:-vms/ubuntu}
if [[ ! -d "$vm" ]]; then
    echo "虚拟机目录不存在，$vm"
    exit 1
fi
out=$(realpath "$vm")/kernel-update.img
if [[ -e "$out" ]]; then
    echo "已存在 $out，请先另存。"
    exit 1
fi
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"

# 隔离宿主机的软件源、包缓存和已安装列表。仅下载 riscv64 包，不在宿主机安装。
mkdir lists packages empty
if (( EUID == 0 )); then
    chmod 711 "$work"
    chown _apt packages
fi
touch status
echo 'deb [arch=riscv64 signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] https://ports.ubuntu.com/ubuntu-ports jammy-updates main' > sources.list
export APT_CONFIG="$work/apt.conf"
cat > "$APT_CONFIG" <<EOF
APT::Architecture "riscv64";
Dir::Etc::parts "$work/empty";
Dir::Etc::sourcelist "$work/sources.list";
Dir::Etc::sourceparts "$work/empty";
Dir::State::lists "$work/lists";
Dir::State::status "$work/status";
Dir::Cache "$work";
Acquire::Languages "none";
EOF
apt-get update
abi=$(apt-cache depends linux-image-generic | awk '/linux-image-[0-9]/ {sub("linux-image-", "", $NF); print $NF}')
[[ "$abi" == *-generic ]]
(cd packages && apt-get download "linux-image-$abi" "linux-modules-$abi")
mke2fs -q -t ext4 -L kernel-update -d packages -F update.img 256M
mv -n update.img "$out"
echo "内核 $abi 和模块已保存到 $out"
echo '请在该机 config.json 的 disks 末尾添加 {"file":"kernel-update.img","read_only":true}'
