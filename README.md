# RISCV_Emulator

用 Go 编写的 64 位 RISC-V 全系统模拟器。OpenSBI 和 U-Boot 从虚拟硬盘引导 Linux 或 Android。可以在终端里使用串口，也可以在浏览器里操作桌面。运行时无需 QEMU。

<p align="center">
  <a href="doc/screens/ubuntu.png"><img src="doc/screens/ubuntu.png" width="39%" alt="Ubuntu 22.04 Xfce 桌面"></a>
  <a href="doc/screens/debian.png"><img src="doc/screens/debian.png" width="39%" alt="Debian 13 Xfce 桌面"></a>
  <a href="doc/screens/android.png"><img src="doc/screens/android.png" width="17%" alt="Android 17 启动器"></a>
</p>

## 启动已有虚拟机

在项目根目录运行。**一台机器一个目录，开机只传目录。** 如果刚克隆仓库，先[创建第一台机器](#创建第一台机器)。

| 客机 | 启动命令 | 登录与操作 |
| --- | --- | --- |
| [Ubuntu Server 22.04.5](doc/Ubuntu启动.md) | `go run . -jit vms/ubuntu` | 终端登录，默认目录可省略 |
| [Ubuntu 22.04 桌面](doc/Ubuntu桌面.md) | `go run . vms/ubuntu-desktop` | 自动安装后用 `admin` 登录 Xfce |
| [Debian 13 串口版](doc/Debian.md) | `go run . vms/debian` | 终端登录，首次启动设置 root 密码 |
| [Debian 13 桌面](doc/Debian.md#安装桌面) | `go run . vms/debian-desktop` | 用安装时创建的 `desktop` 登录 Xfce |
| [Android 17](doc/Android.md) | `go run . vms/android` | 在浏览器中向上拖动解锁，启动较慢 |

图形版会在终端打印本机控制台链接。打开链接后单击画面操作，按 `Ctrl+Alt+G` 释放键盘。Linux 用 `sudo poweroff` 关机，root 直接执行 `poweroff`。Android 在串口执行 `reboot -p`。关闭浏览器后虚拟机仍在运行。

## 创建第一台机器

需要 64 位 Go 1.27.1 或更高版本。以下示例使用 Windows 或 Linux 的 amd64 主机，其他平台启动时请在目录前加 `-jit=false`。建议从 **Debian 串口版** 开始，官方预装盘解压后就能启动。以下命令在仓库根目录执行。Windows 用户在 WSL 的 Ubuntu 终端中制盘，然后回到 PowerShell 启动。

```sh
bash tools/prepare-uboot.sh --firmware-only
bash tools/prepare-debian.sh vms/debian
```

```sh
go run . vms/debian
```

首次开机按串口提示设置时区和 root 密码。创建其他机器时选用新目录。已有目录可直接按上表启动。

- **Debian 桌面**　运行 `bash tools/prepare-debian.sh --desktop vms/debian-desktop`，再按[桌面安装步骤](doc/Debian.md#安装桌面)在客机里安装 Xfce。
- **Ubuntu**　运行 `bash tools/prepare-uboot.sh` 下载[官方 RISC-V 安装镜像](https://cdimage.ubuntu.com/releases/jammy/release/ubuntu-22.04.5-live-server-riscv64.img.gz)，再用 `go run . -jit -autoinstall vms/ubuntu` 安装到新建的 16 GiB 系统盘。首次安装可能需要数小时。要单独保留一台桌面机，换用 `vms/ubuntu-desktop` 并继续[安装 Xfce](doc/Ubuntu桌面.md)。
- **Android**　准备好固件后，用 `python3 tools/prepare-android.py vms/android` 制盘。仅适配[指定的社区 Cuttlefish 镜像](doc/Android.md)，需预留约 20 GiB。新盘实测约 38～47 分钟完成系统初始化，桌面还需额外时间。

> **Ubuntu 自动安装会开启 SSH**，`admin` 和 `root` 的初始密码均为 `123456`。只在隔离的实验网络中使用，登录后请[修改密码](doc/Ubuntu启动.md#登录与-ssh)。

## 文件和配置

| 目录 | 用途 |
| --- | --- |
| [`images/`](images/README.md) | 原始下载、Ubuntu 安装介质和两种桌面离线安装盘，可供多台机器复用 |
| `firmware/` | OpenSBI、U-Boot 的公共副本，首次开机时复制到机器目录 |
| `vms/<名称>/` | 该机的 `config.json`、`system.img`、`fw_dynamic.bin`、`u-boot.bin` |

Git 仓库包含制盘脚本和校验信息。镜像、固件二进制和虚拟机保存在本地。关机后可移动整个机器目录，或修改 [config.json](doc/Ubuntu启动.md#虚拟机目录与配置)。不同目录可同时运行，每块系统盘一次只给一台机器写入。

- **CPU**　支持 RV64GC、B、V（VLEN 128）、H 和 Sv39。最多 64 个 hart，数量由 `cores × threads_per_core` 决定，实际在线数受[客机内核](doc/Ubuntu启动.md#核心与硬件线程)限制。[RVA23 对照表](doc/RVA23.md)列出实现与验证范围，尚未取得完整认证。
- **执行方式**　Windows 和 Linux 的 amd64 主机可用 `-jit`，`-jit=false` 强制解释执行。省略开关时读取 `jit` 配置，未配置时使用解释器。开关写在目录前。
- **图形与声音**　[显示设置](doc/图形与声音.md)支持调整分辨率、刷新率和浏览器渲染方式。VirtIO-GPU 提供 2D 显示，支持键鼠、单点触控和音频，麦克风默认关闭。
- **网络**　另开终端执行 `go run -C router .`，为已接入[虚拟局域网](doc/虚拟网络.md)的机器提供 DHCP、DNS 和出站 NAT。

## 性能对比

Windows，Core i5-14600KF，单位为秒，数值越小越快。循环测试取十次中位数，Ubuntu 从同一份已安装系统盘启动到串口登录提示，取两次平均值。

| 模拟器 | 执行方式 | 三段循环 | Ubuntu 1 hart | Ubuntu 4 hart |
| --- | --- | ---: | ---: | ---: |
| 本项目 | Go 解释器 | 12.136 | 193.67 | 180.03 |
| **本项目** | **amd64 JIT** | **0.857** | **110.54** | **140.20** |
| RVVM | 编译时关闭 JIT | 7.438 | 未测 | 未测 |
| RVVM | 运行时 `-nojit` | 16.398 | 未测 | 未测 |
| RVVM | RVJIT | 0.679 | 未测 | 未测 |
| QEMU | TCG | 1.262 | 52.88 | 33.71 |

本次单 hart Ubuntu 启动从 194 秒降至 111 秒，耗时缩短约 43%。多个 hart 的同步有额外开销，建议先用单 hart 启动。详见[测试程序、版本与方法](doc/性能对比.md)。

## 开发与验证

```sh
go test ./...
go test -C router ./...
```

日常测试无需镜像。准备好 Ubuntu 安装介质后，`go test -tags integration -count=1 ./internal/vm` 引导至 GRUB 即结束，无需重装系统。

[代码索引](doc/开发计划.md) · [指令与 CSR 速查表](doc/RV64GC指令速查.xlsx) · [交叉编译工具链](doc/工具链与指令速查.md) · [RVA20](doc/RVA20.md) · [RVA23](doc/RVA23.md) · [Apache 2.0](LICENSE)
