# RISCV_Emulator

用 Go 编写的 RV64GC 全系统模拟器，可以从虚拟硬盘引导 Ubuntu Server 22.04.5。当前使用解释器，支持 M/S/U 特权级、Sv39、串口、VirtIO 磁盘和有线网卡。多个硬件线程（hart）通过 goroutine 并行运行。

**启动流程**　OpenSBI → U-Boot → GRUB → Linux → systemd → 串口登录

## 快速开始

需要 64 位 Go 1.27.1 或更高版本。首次安装在仓库根目录运行[准备脚本](tools/prepare-uboot.sh)，下载并校验固件和 [Ubuntu Server 22.04.5 RISC-V 官方安装镜像](https://cdimage.ubuntu.com/releases/jammy/release/ubuntu-22.04.5-live-server-riscv64.img.gz)。Linux 上用 `bash tools/prepare-uboot.sh`，Windows 上可用 WSL。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-uboot.sh
go run . -autoinstall vms/lab
```

首次安装会新建 16 GiB 系统盘，运行官方安装器并自动重启，可能需要数小时。若系统盘已存在，程序会拒绝覆盖。想自己分区和创建账号，可用 `go run . vms/manual images/jammy-live-server-riscv64.raw`。

**自动安装默认开启 SSH。** 串口账号 `admin` 和 `root` 的初始密码均为 `123456`。请在隔离的实验网络中使用，首次登录后修改两个密码。用 `sudo poweroff` 关机。

以后只传虚拟机目录即可启动，省略目录时默认打开 `vms/ubuntu`。不同目录可在不同终端同时运行。

```powershell
go run . vms/lab
```

- 关机后可移动整个目录，或编辑 [config.json](doc/Ubuntu启动.md#虚拟机目录与配置) 调整内存、硬盘、网卡和 CPU。默认 1 核 1 线程、4 GiB 内存，`cores × threads_per_core` 最多为 32。
- 多台虚拟机联网时，先在另一终端运行 `go run -C router .`。共用的[虚拟路由器](doc/虚拟网络.md)提供 DHCP、DNS 和出站 NAT。

## 性能对比

在 Windows、i5-14600KF 上测试，单位为秒，越小越快。三段循环使用同一份单 hart RV64I 整数和访存程序，取十次中位数。Ubuntu 从同一份已安装系统盘启动到串口登录提示，取两次平均值。

| 模拟器 | 执行方式 | 三段循环 | Ubuntu 1 hart | Ubuntu 4 hart |
| --- | --- | ---: | ---: | ---: |
| **本项目** | **Go 解释器** | **12.006** | **175.72** | **167.74** |
| 本项目 | JIT（计划中） | | | |
| RVVM | 编译时关闭 JIT | 7.446 | 未测 | 未测 |
| RVVM | 运行时 `-nojit` | 16.523 | 未测 | 未测 |
| RVVM | RVJIT | 0.666 | 未测 | 未测 |
| QEMU | TCG | 1.261 | 52.76 | 33.98 |

短循环的结果不能直接预测系统启动速度。详见[版本、测试程序和耗时分析](doc/性能对比.md)与[本项目优化前后对照](doc/Ubuntu启动.md#纯-go-解释器实测)。

## 开发与验证

```sh
go test ./...
go test -C router ./...
```

日常测试无需镜像。准备好启动材料后，运行 `go test -tags integration -count=1 ./internal/vm` 可引导至 GRUB 并关机，无需重装系统。

[代码索引与开发计划](doc/开发计划.md) · [工具链与指令速查](doc/工具链与指令速查.md) · [RVA20 对照与测试边界](doc/RVA20.md) · [安装、磁盘与登录](doc/Ubuntu启动.md) · [Apache 2.0](LICENSE)
