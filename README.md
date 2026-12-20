# RISCV_Emulator

用 Go 实现的 RV64GC 计算机，支持多核、每核多线程、Sv39、串口、VirtIO 磁盘和有线网卡。启动顺序为 OpenSBI → U-Boot → GRUB → Linux → Ubuntu Server。Go 生成设备树，GRUB 从盘上加载内核和 initrd。

## 启动一台虚拟机

在项目根目录运行，**第一个参数是虚拟机目录**。省略时默认打开 `vms/ubuntu`。

```powershell
go run . vms/ubuntu
```

使用安装时创建的账户登录。用 `sudo poweroff` 关机，`sudo reboot` 重启。关机后可以移动整个目录。每台机器的[配置、固件和硬盘](doc/Ubuntu启动.md#虚拟机目录与配置)都在一起。

```text
vms/ubuntu/
├── config.json      型号、核心数、每核线程数、内存、固件、网卡和磁盘
├── fw_dynamic.bin   OpenSBI
├── u-boot.bin       U-Boot
└── system.img       虚拟硬盘，装有 GPT、EFI 分区和 Ubuntu
```

关机后编辑虚拟机目录中的 `config.json`。默认是 1 核、每核 1 线程。把 `cores` 和 `threads_per_core` 都设为 2，重新启动后用 `nproc` 可看到 4 个逻辑 CPU。多个就绪的 hart [通过 Go 的 goroutine 并行执行](doc/Ubuntu启动.md#核心与硬件线程)，无需额外开关。并行任务可以利用宿主机的多个核心，单线程任务仍受单个 hart 的速度限制。详见[四个 hart 的并行实测](doc/Ubuntu启动.md#四个-hart-的并行实测)。

## 首次安装

**第二个参数是安装镜像**，只在安装时提供。Git 不包含固件、磁盘和虚拟机。首次使用可在 Windows 项目根目录通过 WSL 准备材料。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-uboot.sh
go run . vms/ubuntu images/jammy-live-server-riscv64.raw
```

程序会自动生成配置、复制固件并新建 16 GiB 系统盘。已有同名系统盘时拒绝安装。进入 GRUB 按 Enter，使用官方安装程序选择 **16 GiB 的新盘**，推荐直接分区和 ext4。解释执行较慢，请参阅[安装、配置与升级](doc/Ubuntu启动.md)。

## 同时运行多台机器

在另一个终端安装第二台，安装后只传目录即可。两台可同时读取同一份安装镜像，每块可写硬盘同一时间只交给一个实例。

```powershell
go run . vms/lab images/jammy-live-server-riscv64.raw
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

[开发计划与代码索引](doc/开发计划.md) · [指令编码与手册](doc/工具链与指令速查.md) · [磁盘引导与总线](doc/Ubuntu启动.md) · [启动与计算耗时实测](doc/Ubuntu启动.md#整数指令执行优化)

`go test ./...`、`go vet ./...` 和 `go test -C router ./...` 无需镜像。`go test -tags integration -count=1 -v ./internal/vm` 使用真实固件和安装盘，在临时目录中验证能否进入 GRUB 菜单。

在支持 Go 竞态检测的环境中，可用 `go test -race ./...` 检查共享内存和多 hart 调度。四个 hart 同时更新一个计数器的例子见[并行测试](internal/machine/run_test.go)。
