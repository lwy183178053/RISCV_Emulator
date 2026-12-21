#!/usr/bin/env bash
# 在 Ubuntu 或 WSL 中制作只读桌面安装盘，不修改虚拟机的系统盘。
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/apt-media.sh
installer=$PWD/tools/install-desktop.sh
os=ubuntu
if [[ ${1:-} == --debian ]]; then
    os=debian
    shift
fi
cache=$PWD/images/$os-desktop.img
mkdir -p images
prepare_apt_media "${1:-vms/$os}" desktop.img

packages=(
    xserver-xorg xserver-xorg-input-libinput xserver-xorg-video-fbdev xinit xauth x11-utils x11-xserver-utils
    lightdm lightdm-gtk-greeter accountsservice dbus-user-session dbus-x11 at-spi2-core
    xfce4 xfce4-terminal xfce4-notifyd xterm greybird-gtk-theme elementary-xfce-icon-theme
    fonts-dejavu-core fonts-wqy-zenhei adwaita-icon-theme
    alsa-utils pulseaudio pavucontrol xfce4-pulseaudio-plugin
)
if [[ $os == debian ]]; then
    # Debian 的默认背景和 SVG 图标加载器属于推荐包，精简安装时须显式选中。
    packages+=(desktop-base librsvg2-common)
fi

# 安装时只挂载机器目录里的只读副本，安装完即可移除。
attach_media() {
    cp --sparse=always "$cache" desktop.img
    mv -nT desktop.img "$out"
    [[ ! -e desktop.img ]]
    # prepare-debian.sh 稍后会在新目录里生成含此磁盘的配置。
    if [[ $os == ubuntu || -f ${out%/*}/config.json ]]; then
        echo "$os 桌面安装盘已保存到 $out"
        echo '请在该机 config.json 的 disks 末尾添加 {"file":"desktop.img","read_only":true}'
    fi
}

if [[ -f $cache ]]; then
    # 软件源签名由客机里的 APT 验证。另核对盘内会以 root 执行的脚本及包清单。
    if [[ $(e2label "$cache") != "$os-desktop" ]] ||
        ! debugfs -R 'cat /install-desktop.sh' "$cache" 2>/dev/null | cmp -s - "$installer" ||
        ! debugfs -R 'cat /packages.txt' "$cache" 2>/dev/null | sort | cmp -s - <(printf '%s\n' "${packages[@]}" | sort); then
        echo "桌面安装盘与当前版本不匹配，请另存 $cache 后重新生成。" >&2
        exit 1
    fi
    attach_media
    exit 0
fi

# 保留发行版的原签名和索引，客机离线安装时仍能验证包的来源。
cat >> "$APT_CONFIG" <<EOF
Acquire::IndexTargets::deb::Packages::KeepCompressed "true";
Acquire::IndexTargets::deb::Packages::KeepCompressedAs "xz";
EOF
suites=(jammy jammy-updates jammy-security)
sections=(main universe)
security=$mirror
if [[ $os == debian ]]; then
    # prepare-debian.sh 固定的云盘从 128 MiB 开始存放根分区。只读提取已装包和签名密钥。
    root="${out%/*}/system.img?offset=$((128 << 20))"
    debugfs -R 'dump /var/lib/dpkg/status status' "$root"
    debugfs -R 'dump /usr/share/keyrings/debian-archive-keyring.pgp archive.gpg' "$root"
    [[ -s status ]]
    echo '506b815cbb32d9b6066b4a2aa524071e071761e7e7f68c3ac74f3061ba852017  archive.gpg' | sha256sum -c -
    key=$work/archive.gpg
    mirror=https://deb.debian.org/debian
    security=https://deb.debian.org/debian-security
    suites=(trixie trixie-updates trixie-security)
    sections=(main)
fi
for suite in "${suites[@]}"; do
    url=$mirror
    if [[ $suite == *-security ]]; then url=$security; fi
    echo "deb [arch=riscv64 signed-by=$key] $url $suite ${sections[*]}" >> sources.list
done
apt-get update

mkdir -p media/dists
cp "$installer" media/
for suite in "${suites[@]}"; do
    dir=media/dists/$suite
    mkdir "$dir"
    cp lists/*_dists_"${suite}_InRelease" "$dir/InRelease"
    for section in "${sections[@]}"; do
        mkdir -p "$dir/$section/binary-riscv64"
        cp lists/*_dists_"${suite}_${section}_binary-riscv64_Packages.xz" "$dir/$section/binary-riscv64/Packages.xz"
    done
done

printf '%s\n' "${packages[@]}" > media/packages.txt
apt-get -y --no-install-recommends --download-only --print-uris install "${packages[@]}" > urls
apt-get -y --no-install-recommends --download-only install "${packages[@]}"

# 缓存文件名含版本前缀，按 APT 给出的 URL 还原仓库中的路径。
python3 - <<'PY'
from pathlib import Path
from urllib.parse import unquote, urlsplit

for line in Path('urls').read_text().splitlines():
    if line.startswith("'https://"):
        url, name, *_ = line.split()
        path = unquote(urlsplit(url.strip("'")).path).split('/', 2)[2]
        if not path.startswith('pool/') or '..' in Path(path).parts:
            raise ValueError(path)
        target = Path('media') / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.hardlink_to(Path('packages') / name)
PY
mke2fs -q -t ext4 -L "$os-desktop" -d media -F desktop.img 256M
mv -nT desktop.img "$cache"
[[ ! -e desktop.img ]]
attach_media
