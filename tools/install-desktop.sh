#!/usr/bin/env bash
# 在客机里运行。只为本次安装使用只读盘上的发行版签名软件源。
set -euo pipefail
media=$(cd "$(dirname "$0")" && pwd)
source /etc/os-release
case "${ID:-}-${VERSION_CODENAME:-}" in
    ubuntu-jammy) sections='main universe' ;;
    debian-trixie) sections=main ;;
    *) echo "请在 Ubuntu 22.04 或 Debian 13 客机中运行。" >&2; exit 1 ;;
esac
if [[ $EUID != 0 || $(dpkg --print-architecture) != riscv64 || ! -f "$media/dists/$VERSION_CODENAME/InRelease" ]]; then
    echo "请挂载匹配的桌面安装盘，在 RISC-V 客机中以 root 身份运行。" >&2
    exit 1
fi
mapfile -t packages < "$media/packages.txt"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
chmod 755 "$work"
mkdir "$work/lists"
for suite in "$VERSION_CODENAME" "$VERSION_CODENAME-updates" "$VERSION_CODENAME-security"; do
    echo "deb [signed-by=/usr/share/keyrings/$ID-archive-keyring.gpg] file:$media $suite $sections" >> "$work/sources.list"
done
opts=(-o Dir::Etc::sourcelist="$work/sources.list" -o Dir::Etc::sourceparts=-
      -o Dir::State::lists="$work/lists" -o Acquire::By-Hash=no -o Acquire::Languages=none)
apt-get "${opts[@]}" update
DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l apt-get "${opts[@]}" --no-remove --no-install-recommends -y install "${packages[@]}"

# 只为未配置的桌面提供默认值，保留已有文件和用户自己的 Xfce 设置。
write_default() {
    [[ ! -e "$1" && ! -L "$1" ]] || return 0
    mkdir -p "$(dirname "$1")"
    cat > "$1"
}

# VirtIO-GPU 提供 2D 显示。关闭 glamor 和窗口合成，避免在客机 CPU 上再模拟一层 OpenGL。
if [[ ! -e /etc/X11/xorg.conf ]]; then
    write_default /etc/X11/xorg.conf.d/20-myrv64.conf <<'EOF'
Section "Device"
    Identifier "MyRV64"
    Driver "modesetting"
    Option "AccelMethod" "none"
EndSection
EOF
fi
write_default /etc/xdg/xfce4/xfconf/xfce-perchannel-xml/xfwm4.xml <<'EOF'
<channel name="xfwm4" version="1.0">
  <property name="general" type="empty">
    <property name="use_compositing" type="bool" value="false"/>
  </property>
</channel>
EOF

# LightDM 的软件包会登记 display-manager.service，客机只需切到图形目标。
systemctl set-default graphical.target
echo "XFCE 已安装，请卸载安装盘并正常关机。"
