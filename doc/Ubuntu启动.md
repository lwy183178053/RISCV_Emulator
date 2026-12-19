# 从一条 SB 指令到 Ubuntu

## 先运行

在项目根目录执行 `go run . -ubuntu`。第一次需要[准备启动材料](#准备启动材料)。本工作区已生成镜像，直接运行即可。

启动时先看到 OpenSBI 的平台信息，再看到 Linux 内核日志。出现 `bash-5.1#` 后，在模拟器里依次执行。

```sh
uname -r
dpkg --print-architecture
cat /etc/os-release
cat /proc/cpuinfo
mount | grep vda
exit
```

本机测试约半分钟到达提示符。预期内核为 `6.8.0-41-generic`，系统为 Ubuntu 22.04.5 LTS，架构为 `riscv64`。CPU 信息中能读到 `sv39`，根挂载点在 `/dev/vda` 上。最后一行关机并退回宿主机。

### 想写文件或启动 systemd 时

默认的快速模式运行 [rv-shell](../tools/ubuntu-shell.sh)，挂载 proc、sysfs 等文件系统后在串口启动 Bash。根磁盘只读，`/tmp` 和 `/run` 在内存里。加 `-rw` 可将文件保存到磁盘。建议先复制一份盘做实验。

```powershell
Copy-Item images/ubuntu.img images/lab.img
go run . -ubuntu -disk images/lab.img -rw
```

在 Ubuntu 中执行 `echo hello > /root/test.txt`，再执行 `exit`。重新运行 `go run . -ubuntu -disk images/lab.img`，用 `cat /root/test.txt` 验证持久化。

需要 systemd 服务时执行 `go run . -ubuntu -systemd -disk images/lab.img`。该模式会**读写镜像**，PID 1 为 systemd。内核命令行选择多用户模式、关闭云初始化和多路径存储，启用 ttyS0 本地 root 调试控制台。控制台免登录，虚拟机未接入网络。

本机首次启动约 90 秒后可输入命令，约 14 分钟后所有启动任务完成。后台服务的日志可能与提示符交错，按回车可重新显示提示符。用下面的命令核对系统状态。

```sh
cat /proc/1/comm
systemctl is-system-running --wait
systemctl is-active multi-user.target
systemctl --failed --no-pager
poweroff
```

本机依次得到 `systemd`、`running`、`active`，失败单元数为 0。等看到 `Power down` 后再打开同一镜像。不要同时启动两个写入同一文件的实例。终端的 `Ctrl+C` 交给客户机处理，`Ctrl+]` 可以强制退出模拟器，未同步的磁盘写入可能丢失。

## 总线究竟模拟了什么

软件只需要能观察到地址和读写的结果。总线负责选择目标设备。真实硬件中的时钟、握手和仲裁时序在当前模型中省略。

```text
CPU 取指、加载或存储
        │
        ├─ Bare 或 Sv39 页表转换
        ├─ PMP 物理权限检查
        ▼
      物理总线
        ├─ 0x00100000   关机寄存器
        ├─ 0x02000000   CLINT 定时器和软件中断
        ├─ 0x0C000000   PLIC 外部中断控制器
        ├─ 0x10000000   UART 串口，IRQ 10
        ├─ 0x10001000   第一块 VirtIO 磁盘，IRQ 1
        └─ 0x80000000   RAM 起点
```

这些地址参考 [QEMU virt 的布局](https://github.com/qemu/qemu/blob/master/hw/riscv/virt.c)。512 MiB RAM 的范围是 `0x80000000` 到 `0x9FFFFFFF`，两端都包括。低地址的外设不会占用这段 RAM。设备树把同一组参数告诉固件和 Linux，程序不用自己猜外设在哪。

[串口小实验](../testdata/uart.s)中有两条 `SB`。第一条把 65 写到 RAM，随后用 `LBU` 读回来。第二条把同一个 65 写到串口发送寄存器，终端显示字符 A。

```powershell
New-Item -ItemType Directory -Force -Path build | Out-Null
riscv64-unknown-elf-gcc -march=rv64gc -mabi=lp64d -nostdlib '-Wl,-Ttext=0x80000000,--no-relax' testdata/uart.s -o build/uart.elf
riscv64-unknown-elf-objcopy -O binary -j .text build/uart.elf build/uart.bin
go run . -bin build/uart.bin
```

最后一条 `SB` 会打印 `UART TX = "A"`。沿 [access.go](../internal/cpu/access.go) → [mmu.go](../internal/cpu/mmu.go) → [bus.go](../internal/machine/bus.go) → [uart.go](../internal/machine/uart.go) 追踪一次写入。串口读数据会取走字节，所以 CPU 取指和原子操作只允许访问 RAM。

### 输入一个 A，CPU 怎么知道去执行内核代码

执行下面的[串口中断实验](../internal/machine/bus_test.go)。它只用 64 字节 RAM 和五条指令，不需要任何镜像。实验先设置好中断委托和入口，再向串口接收队列放入一个 A。

```powershell
go test -count=1 -run '^TestUARTInterrupt$' -v ./internal/machine
```

| 当前 PC | 发生的事 | 下一条 PC | 执行后权限 |
| --- | --- | --- | --- |
| `0x80000000` | PLIC 报告串口中断，CPU 把当前 PC 存到 `sepc`，跳到 `stvec` | `0x80000020` | `01` S |
| `0x80000020` | `LW` 从 PLIC 领取中断号 10 | `0x80000024` | `01` S |
| `0x80000024` | `LBU` 从 UART 取出 65，也就是 A | `0x80000028` | `01` S |
| `0x80000028` | `SW` 把 10 写回 PLIC，表示处理完成 | `0x8000002C` | `01` S |
| `0x8000002C` | `SRET` 从 `sepc` 恢复 PC，从 `SPP` 恢复权限 | `0x80000000` | `00` U |
| `0x80000000` | 用户程序的 `ADDI` 终于执行，x1 得到 42 | `0x80000004` | `00` U |

同一个 `0x80000000` 出现两次。第一次 CPU 在指令执行前响应了中断，第二次才真正执行加法。实验把用户程序和处理程序放在相距 32 字节的位置，便于观察。CPU 根据中断委托、入口寄存器和返回指令改变权限，无需识别哪段代码属于 Linux。

### 磁盘是怎样接入的

驱动在 RAM 中放好请求头、数据缓冲区和完成状态的地址，再通过 MMIO 通知磁盘。设备检查缓冲区范围并读写镜像，更新完成队列，最后经 PLIC 提醒 CPU。用 [块设备测试](../internal/virtio/block_test.go) 可以单独观察读写、只读保护和越界处理。当前支持 [VirtIO 1.x](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html) 的单个分离式队列，扇区为 512 字节。

命令行的 `-disk` 指定一块盘。想观察 Linux 如何识别两块独立硬盘，可读[双盘实验](../disks_test.go)并运行 `go test -tags integration -count=1 -run '^TestTwoDisks$' -v .`。实验先调用两次 `AttachDisk` 接入临时盘，再从内存启动 BusyBox。内核把第一块盘的 `/sys/block/vda/ro` 报为 1，第二块盘的 `/sys/block/vdb/ro` 报为 0。关机后再从宿主机读取文件，只有第二块盘的内容发生变化。

## 从固件到用户态

1. Go 将固件放在 `0x80000000`，内核放在 `0x80200000`，在 RAM 顶部预留 2 MiB 放 DTB。512 MiB 配置下 DTB 地址是 `0x9FE00000`。
2. CPU 以 M 模式进入 OpenSBI。a0 是 hart 编号 0，a1 是 DTB 地址。带内核启动时 a2 指向 `0x80100000` 的 [fw_dynamic_info](https://github.com/riscv-software-src/opensbi/blob/v1.9/include/sbi/fw_dynamic.h)，指定下一阶段入口和 S 模式。
3. OpenSBI 设置 PMP、异常和中断委托。内核从 S 模式开始，建立 Sv39 页表，初始化串口、定时器和 VirtIO 驱动。
4. Ubuntu 内核能直接挂载 ext4 根盘，再执行选定的 PID 1。用户态的 Bash、dpkg 和 systemd 都来自 Ubuntu。

单独用 `-sbi` 时使用 `fw_jump.bin`，它将 DTB 移至 `0x82200000`。这个地址与本版 Ubuntu 的内核范围重叠，因此 Linux 路径使用 `fw_dynamic.bin`。

### 不接硬盘的对照实验

```powershell
go run . -kernel images/ubuntu-Image -initrd images/busybox.cpio
```

看到 `/ #` 后执行 `cat /proc/mounts`、`uname -m` 和 `exit`。这次内核解包 initramfs 后运行 [init](../tools/busybox-init.sh)，根文件系统在内存中，不会发现 `/dev/vda`。关机后内存内的改动消失。

## 准备启动材料

本地已有镜像可跳过本节。换电脑时可以复制已生成的文件，或将下面两份官方压缩包放入项目后重新制作。

| 目录 | 文件与来源 |
| --- | --- |
| `firmware/` | [OpenSBI 1.9](https://github.com/riscv-software-src/opensbi/releases/tag/v1.9) 中的 `opensbi-1.9-rv-bin.tar.xz` |
| `images/` | [Ubuntu Jammy 发布目录](https://cdimage.ubuntu.com/releases/jammy/release/) 中的 `ubuntu-22.04.5-live-server-riscv64.img.gz` |

在 Ubuntu 或 WSL 中需要 `squashfs-tools`、`e2fsprogs`、`xz-utils` 及常用 GNU 命令。制作无盘实验另需 `cpio`。需要 root 权限来保留系统文件属主、权限和设备节点。Windows 下在项目根目录执行一次。

```powershell
wsl.exe -d Ubuntu-22.04 -u root --exec bash tools/prepare-ubuntu.sh
```

[制作脚本](../tools/prepare-ubuntu.sh)校验两份压缩包，提取 Live Media 分区中的内核、Ubuntu Server Minimal 根文件系统和配套内核模块，生成独立的 2 GiB ext4 系统盘。它会保留原始安装镜像，遇到已存在的 `images/ubuntu.img` 会停止。已有用户文件时请先备份或另存系统盘。当前流程直接引导内核，未运行 UEFI、GRUB 或交互式安装程序。

## 在另一台电脑上运行

在 Windows 上执行 `go build -o build/rv.exe .`，然后按下图复制文件。固件、内核和根文件系统均为 RISC-V 版本。模拟器本身应按宿主机平台编译。

```text
MyRV64/
├── rv.exe
├── firmware/
│   └── fw_dynamic.bin
└── images/
    ├── ubuntu-Image
    └── ubuntu.img
```

进入 `MyRV64` 目录执行 `.\rv.exe -ubuntu`，程序从当前目录查找固件和镜像。单独运行 `-sbi` 需多复制一份 `firmware/fw_jump.bin`，无盘实验另需 `images/busybox.cpio`。整机模拟在本地执行，目标电脑无需安装 Go、交叉编译器或 QEMU。

## 已知边界

- 单 hart、Sv39、串口、单队列块设备。尚无网卡、图形、USB 或完整硬件时序。没有联网时，Snap 商店等在线操作可能报告无法解析域名。
- 内核日志中可能出现 `syscon-poweroff` 返回 `-16`，此时 SBI 已注册关机处理程序。测试以实际看到 `Power down` 并退出为准。
- 模拟时钟按执行步推进，空闲时可快进到定时器事件。客机时间与宿主机墙上时间会有偏差。
