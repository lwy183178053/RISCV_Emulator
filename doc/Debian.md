# Debian 13 RISC-V

如果已经创建好虚拟机，直接使用下表的启动命令。已安装桌面的机器无需再挂载 `desktop.img`。

在仓库根目录操作。Ubuntu 或 WSL 负责制盘，Windows PowerShell 或 Linux 负责运行。准备固件和系统盘需要 Bash、curl、tar、xz、dpkg-deb，桌面版还需要 APT、Python 3 和 e2fsprogs。

## 选一种配置

首次使用先运行 `bash tools/prepare-uboot.sh --firmware-only` 准备 OpenSBI 和 U-Boot。再创建一台机器，已有目录会拒绝覆盖。

| 用途 | 制盘 | 启动 |
|---|---|---|
| 纯串口 | `bash tools/prepare-debian.sh vms/debian` | `go run . vms/debian` |
| Xfce 桌面 | `bash tools/prepare-debian.sh --desktop vms/debian-desktop` | `go run . vms/debian-desktop` |

脚本先在 `images/` 查找 `debian-13-nocloud-riscv64-20261217-2695.tar.xz`，缺少时下载并保留 Debian 的 [nocloud 预装镜像](https://cloud.debian.org/images/cloud/trixie/20261217-2695/debian-13-nocloud-riscv64-20261217-2695.tar.xz)，按固定的 [SHA-512](https://cloud.debian.org/images/cloud/trixie/20261217-2695/SHA512SUMS) 校验后将 `disk.raw` 解为 3 GiB 的 `system.img`。已有同版压缩包可将本地路径作为最后一个参数。

启动时只传机器目录。U-Boot 从系统盘的 EFI 分区加载 GRUB，再由 GRUB 加载 Linux。默认使用 1 个 hart、3 GiB 内存、JIT，未接网卡。宿主不支持 JIT 时加 `-jit=false`，例如 `go run . -jit=false vms/debian`。

## 第一次启动

先看启动模拟器的终端。GRUB 可能提示 `no suitable video mode found`。如果随后出现 `Loading Linux`，继续等待即可。引导阶段使用串口，图形显示由 Linux 加载 VirtIO-GPU 驱动后接管。

[systemd-firstboot](https://manpages.debian.org/trixie/systemd/systemd-firstboot.1.en.html) 提示后按回车，填写时区（如 `Asia/Shanghai`）和自选的 root 密码。看到 `localhost login:` 后用 root 登录。纯串口版到这里即可使用，关机用 `poweroff`。

## 安装桌面

`--desktop` 会加上虚拟显示器、键鼠、声卡和只读盘 `desktop.img`。脚本将桌面软件包盘保存在 `images/debian-desktop.img`，向新机器复制一份供安装时使用。客机在本地验证 Debian 仓库签名并安装 Xorg、LightDM、Xfce 和音频工具，无需联网。

在串口以 root 登录，创建普通账户 `desktop`。用 `passwd` 单独设置它的登录密码。

```sh
adduser --disabled-password --comment '' desktop && passwd desktop
```

等密码设置成功，再运行下面的命令。安装成功后会卸载只读盘并关机。

```sh
mount -o ro LABEL=debian-desktop /mnt && bash /mnt/install-desktop.sh && umount /mnt && poweroff
```

构建图标缓存和生成 initramfs 都需要时间。本次测试在 `Setting up elementary-xfce-icon-theme` 停留了约 7 分钟，随后自动继续。

安装完成并关机后，在 `config.json` 的 `disks` 中仅保留 `[{"file":"system.img"}]`。再次启动，打开终端显示的本机控制台链接，使用 `desktop` 账号登录。默认关闭麦克风。要换分辨率，先关机再修改 `config.json` 里的 `display.width` 和 `display.height`。显卡型号和刷新率见[显示参数表](图形与声音.md#打开控制台)。

只读盘里的更新索引有有效期。若 APT 提示过期，先关机并另存 `images/debian-desktop.img` 和机器目录里的 `desktop.img`，再运行 `bash tools/prepare-desktop.sh --debian vms/debian-desktop` 重新生成。请保留原来的 `system.img`。

## 实测

在 Windows、Core i5-14600KF、Go 1.27.1 上，用本模拟器从全新的 Debian 13.8 云盘启动。桌面测试将 `memory_mib` 改为 `2048`，使用单 hart 和 JIT。客机全程离线，安装了 301 个包（约 199 MB），更新了 GRUB 和 initramfs。关机前根分区尚余约 1.2 GiB。

首次开机约 2 分钟后出现初始设置。安装脚本耗时 32 分 13 秒，从上电到自动关机共 35 分 27 秒。测试自动输入了时区和密码，计时不含宿主制盘和下载。不同机器和仓库版本的耗时会有变化。

移除安装盘后，单独从系统盘启动。约 2 分 38 秒出现串口登录提示，3 分 17 秒首次查看控制台时已显示 LightDM 登录框。已通过浏览器登录 1280×720 的 Xfce 桌面，验证了键鼠、终端和立体声播放。进入桌面后，壁纸可能先于面板和程序栏出现，请等待它们加载完成。
