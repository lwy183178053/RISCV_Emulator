# Ubuntu 22.04 图形桌面

已有桌面机可直接运行 `go run . vms/ubuntu-desktop`，在浏览器打开终端输出的本机控制台链接，用普通账号登录。以下步骤仅用于新装桌面。

在已经装好的 [Ubuntu 22.04.5 Server riscv64](Ubuntu启动.md) 上安装 Xorg、Xfce 和 LightDM，继续使用原系统盘和登录账号。桌面包含终端、文件管理器、中文字体和音量控制。菜单中的浏览器和邮件程序需另行安装。

## 1. 在宿主机准备安装盘

要同时保留独立的服务端和桌面版，先在新目录 `vms/ubuntu-desktop` [安装 Ubuntu Server](Ubuntu启动.md#安装-ubuntu)。下面以这台机器为例。用 `sudo poweroff` 关闭客机后再制盘。实测 1 个 hart、2048 MiB 和 4 个 hart、4096 MiB 两种配置都能登录桌面。宿主机的 Ubuntu 或 WSL 需要联网，并装有 Bash、APT、ubuntu-keyring、ca-certificates、Python 3.10 或更高版本和 e2fsprogs。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-desktop.sh vms/ubuntu-desktop
```

[制盘脚本](../tools/prepare-desktop.sh)使用临时 APT 配置，从 Ubuntu 的 `jammy`、`jammy-updates` 和 `jammy-security` 仓库获取 RISC-V 软件包。生成的 `images/ubuntu-desktop.img` 是一块 256 MiB 的 ext4 数据盘，保留了 Ubuntu 签名索引，客机可以离线验证和安装。脚本优先复用该盘，复制为机器目录里的 `desktop.img`。若 APT 提示索引过期，按[镜像目录说明](../images/README.md#如何复用)重新制作。

在 `config.json` 的 `disks` 数组末尾追加以下对象。保留原系统盘为第一项，注意补上前一项结尾的逗号。

```json
{ "file": "desktop.img", "read_only": true }
```

## 2. 在客机安装

运行 `go run . vms/ubuntu-desktop`。在 Linux 串口中登录已有账号，确认能看到卷标 `ubuntu-desktop`。

```sh
lsblk -f
sudo mount -o ro LABEL=ubuntu-desktop /mnt
sudo bash /mnt/install-desktop.sh
sudo umount /mnt
sudo poweroff
```

等[安装脚本](../tools/install-desktop.sh)显示成功后再卸载数据盘。脚本核对客机架构与发行版，使用 APT 安装依赖，并将默认启动目标设为 `graphical.target`。安装时会写入系统盘，软件包数量和用时取决于已有系统。

这一步只需运行一次。在 i5-14600KF 上使用 2 个 hart、2048 MiB 和 JIT 给最小化的 Server 副本安装桌面，实测安装和升级了约 240 个包，额外占用约 320 MB。客机离线安装约 31 分钟，不含开机时间。测试时宿主机也在执行其他任务。

当前的 VirtIO-GPU 提供 2D 显示。为避免在客机 CPU 上用软件 OpenGL 重绘桌面，脚本在未配置时为 Xorg 设置 `modesetting` 和 `AccelMethod "none"`，同时默认关闭 Xfce 窗口合成。已有配置会保留。

## 3. 打开图形控制台

关机后从 `disks` 中移除 `desktop.img`。在配置文件的最外层添加以下两项，和 `cores`、`disks` 同级。

```json
{
  "display": { "gpu": "virtio-gpu", "renderer": "webgl2", "width": 1280, "height": 720, "mode_hz": 60, "refresh_hz": 30 },
  "sound": { "microphone": false }
}
```

上面的片段仅列出新增项。重新执行 `go run . vms/ubuntu-desktop`，在支持 JIT 的 amd64 宿主机上也可以用 `go run . -jit vms/ubuntu-desktop`。

用宿主机的浏览器打开启动时打印的“本机控制台”链接。串口仍然显示启动日志，在客机的 LightDM 启动前，浏览器里可能暂时没有画面。看到登录框后点击画面，用已有的普通用户登录，桌面会话选择 Xfce。按 `Ctrl+Alt+T` 打开客机终端，按 `Ctrl+Alt+G` 释放键盘。

在控制台中打开“声音”，再到客机桌面终端中检查分辨率并播放一段测试音。配置中的 `"microphone": false` 会关闭麦克风输入。

```sh
xrandr --current | head
pactl list short sinks
paplay /usr/share/sounds/alsa/Front_Center.wav
```

## 检查驱动

如果已用过 Xfce 的账号输入时画面明显滞后，可以在桌面终端执行 `xfconf-query -c xfwm4 -p /general/use_compositing -s false` 关闭窗口合成。改为 `true` 可重新开启。

如果浏览器没有显示登录界面，可以通过串口检查服务、显示设备和输入设备。

```sh
systemctl status lightdm --no-pager
ls /dev/dri
grep -E 'MyRV64|virtio' /proc/bus/input/devices
cat /proc/asound/cards
sudo tail -30 /var/log/Xorg.0.log
```

要恢复纯命令行启动，在客机中执行 `sudo systemctl set-default multi-user.target` 后关机，再从配置中去掉 `display` 和 `sound`。桌面软件保留，之后可用 `sudo systemctl set-default graphical.target` 重新启用。
