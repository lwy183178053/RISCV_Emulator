#!/usr/bin/env bash
# 为内核盘和桌面盘隔离 APT 软件源、索引和包缓存，默认使用 Ubuntu riscv64。
prepare_apt_media() {
    local vm=$1 disk=$2
    if [[ ! -d "$vm" ]]; then
        echo "虚拟机目录不存在，$vm" >&2
        exit 1
    fi
    out=$(realpath "$vm")/$disk
    if [[ -e "$out" || -L "$out" ]]; then
        echo "已存在 $out，请先另存。" >&2
        exit 1
    fi
    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    mkdir lists packages empty
    if (( EUID == 0 )); then
        chmod 711 "$work"
        chown _apt packages
    fi
    touch status
    mirror=https://ports.ubuntu.com/ubuntu-ports
    key=/usr/share/keyrings/ubuntu-archive-keyring.gpg
    export APT_CONFIG="$work/apt.conf"
    cat > "$APT_CONFIG" <<EOF
APT::Architecture "riscv64";
Dir::Etc::parts "$work/empty";
Dir::Etc::sourcelist "$work/sources.list";
Dir::Etc::sourceparts "$work/empty";
Dir::State::lists "$work/lists";
Dir::State::status "$work/status";
Dir::State::extended_states "$work/extended_states";
Dir::Cache "$work";
Dir::Cache::archives "$work/packages";
Acquire::Languages "none";
Acquire::Retries "3";
EOF
}
