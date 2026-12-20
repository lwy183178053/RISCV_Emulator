# RISCV_Emulator

用 Go 实现的 RV64GC 计算机，支持多核、每核多线程、Sv39、串口、VirtIO 磁盘和有线网卡。启动顺序为 OpenSBI → U-Boot → GRUB → Linux → Ubuntu Server。Go 生成设备树，GRUB 从盘上加载内核和 initrd。

默认启用 Svade，单 hart 和多 hart 均使用 64 字节的 LR/SC 保留区域。规范原文、逐项实现和测试边界见 [RVA20 对照表](doc/RVA20.md)。

## 启动一台虚拟机

在项目根目录运行，**第一个位置参数是虚拟机目录**。省略时默认打开 `vms/ubuntu`。

```powershell
go run . vms/ubuntu
```

手动安装用自己创建的账户登录。用 `-autoinstall` 新装的机器可在串口登录 `admin` 或 `root`，初始密码均为 `123456`。输入密码时不回显。用 `sudo poweroff` 关机，`sudo reboot` 重启。关机后可以移动整个目录。每台机器的[配置、固件和硬盘](doc/Ubuntu启动.md#虚拟机目录与配置)都在一起。

```text
vms/ubuntu/
├── config.json      型号、核心数、每核线程数、内存、固件、网卡和磁盘
├── fw_dynamic.bin   OpenSBI
├── u-boot.bin       U-Boot
└── system.img       虚拟硬盘，装有 GPT、EFI 分区和 Ubuntu
```

关机后编辑虚拟机目录中的 `config.json`。默认是 1 核、每核 1 线程。把 `cores` 和 `threads_per_core` 都设为 2，重新启动后用 `nproc` 可看到 4 个逻辑 CPU。多个就绪的 hart [通过 Go 的 goroutine 并行执行](doc/Ubuntu启动.md#核心与硬件线程)，无需额外开关。并行任务可以利用宿主机的多个核心，单线程任务仍受单个 hart 的速度限制。详见[四个 hart 的并行实测](doc/Ubuntu启动.md#四个-hart-的并行实测)。

## 首次安装

Git 不包含固件、磁盘和虚拟机。缺少安装材料时，在 Windows 项目根目录通过 WSL 准备一次。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-uboot.sh
```

**自动安装**时把 `-autoinstall` 放在目录前，选择一台新机器。

```powershell
go run . -autoinstall vms/lab
```

程序自动接入 `images/jammy-live-server-riscv64.raw`，新建 16 GiB 系统盘，由 Ubuntu 官方安装器离线安装最小系统。无需按键，完成后自动移除安装介质并重启。解释执行可能需要数小时。以后启动只需 `go run . vms/lab`。

**自动安装默认启用 SSH，固定密码仅用于可信实验网络。** 另一台联网的虚拟机可用 `ssh admin@目标虚拟机IP` 登录，管理员操作用 `sudo`。对外开放前请修改两个账号的密码，详见[登录与 SSH](doc/Ubuntu启动.md#登录与-ssh)。

**手动安装**时省略开关，在目录后传入镜像。进入 GRUB 按 Enter，自行选择分区和账户。

```powershell
go run . vms/manual images/jammy-live-server-riscv64.raw
```

两种安装方式都会生成缺失的配置和固件副本，并拒绝覆盖已有系统盘。详见[自动安装和手动安装](doc/Ubuntu启动.md#安装-ubuntu)。

## 同时运行多台机器

不同目录可以在不同终端同时启动。两台可同时读取同一份安装镜像，每块可写硬盘同一时间只交给一个实例。

```powershell
go run . vms/ubuntu
go run . vms/lab
```

## 让多台虚拟机联网

在项目根目录另开一个终端运行路由器，同一组虚拟机只需启动一次。

```powershell
go run -C router .
```

各台虚拟机仍用 `go run . 虚拟机目录` 启动。新建机器会分配独立 MAC，Ubuntu 可用 DHCP 获得 IPv4 地址。路由器提供局域网互通、DNS 和出站 NAT。未运行路由器时网线处于断开状态。

在 [router/config.json](router/config.json) 中调整网段、网关、MTU 和 DHCP 地址池。若更改宿主机上的监听地址或端口，也要修改虚拟机 `network` 里的 `router_ip` 或 `router_port`。详见[虚拟网络](doc/虚拟网络.md)。

## 阅读与验证

[开发计划与代码索引](doc/开发计划.md) · [指令编码与手册](doc/工具链与指令速查.md) · [磁盘引导与总线](doc/Ubuntu启动.md) · [解释器优化进度](doc/Ubuntu启动.md#解释器优化进度) · [缓存和指令融合实测](doc/Ubuntu启动.md#缓存和指令融合实测)

日常修改用 `go test ./...`、`go vet ./...` 和 `go test -C router ./...`，无需镜像。改到固件或引导时，可用 `go test -tags integration -count=1 -v ./internal/vm` 读取真实安装盘，到 GRUB 菜单后关机。需要验证 Linux 时直接启动已有系统盘。只有检查安装流程时才在独立的新目录运行 `-autoinstall`。

在支持 Go 竞态检测的环境中，可用 `go test -race ./...` 检查共享内存和多 hart 调度。四个 hart 同时更新一个计数器的例子见[并行测试](internal/machine/run_test.go)。
