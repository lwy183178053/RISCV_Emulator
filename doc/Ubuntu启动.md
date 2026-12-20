# Ubuntu 磁盘引导与总线

## 运行已有系统

在项目根目录执行 `go run . vms/ubuntu`，也可以直接运行 `go run .` 打开这台默认机器。模拟器读取目录中的 `config.json`，把 OpenSBI 和 U-Boot 载入内存。系统盘通过 VirtIO 按扇区访问。

```text
上电 → OpenSBI (M) → U-Boot (S) → EFI 分区里的 GRUB
                                  ↓
                    /boot/grub/grub.cfg
                                  ↓
                    /boot/vmlinuz-* 和 /boot/initrd.img-*
                                  ↓
                    Linux 按 UUID 挂载根文件系统
                                  ↓
                    systemd → 串口登录
```

进入 GRUB 后按 Enter 可立即启动选中项。出现 `login:` 后用安装时创建的用户登录，输入密码时没有回显。用下面的命令确认内核、系统、磁盘和启动参数。

```sh
uname -r
dpkg --print-architecture
cat /etc/os-release
lsblk -o NAME,SIZE,RO,PTTYPE,FSTYPE,MOUNTPOINTS
cat /proc/cmdline
cat /proc/1/comm
```

`sudo reboot` 会重启虚拟机。用 `sudo poweroff` 正常关机，等待串口显示 `Power down` 并退回宿主机。终端的 Ctrl+C 交给客机处理，Ctrl+] 强制退出，未同步的写入可能丢失。同一个系统盘同一时间只交给一个实例写入。

如果启动时看到 `pm_power_off already claimed for sbi_srst_power_off`，接着出现 `syscon-poweroff ... error -16`，说明内核已经通过 SBI 接管关机，第二个[关机驱动](https://github.com/torvalds/linux/blob/v6.8/drivers/power/reset/syscon-poweroff.c)注册时发现入口已占用。这种情况下仍可用 `sudo poweroff` 正常关机。

## 虚拟机目录与配置

命令格式是 `go run . [虚拟机目录 [安装镜像]]`。目录决定了要运行哪台机器。命令行的安装镜像路径相对于当前工作目录，配置里的文件路径相对于虚拟机目录。路径中有空格时用双引号括起来。

| 操作 | 命令 |
| --- | --- |
| 启动默认机器 | `go run .` |
| 启动指定机器 | `go run . vms/ubuntu` |
| 新装另一台机器 | `go run . vms/lab images/jammy-live-server-riscv64.raw` |
| 启动第二台机器 | `go run . vms/lab` |

没有配置时，模拟器会在首次安装时生成下面的 `config.json`。也可以先建目录并手写配置，再执行安装命令。

```json
{
  "model": "MyRV64",
  "cores": 1,
  "threads_per_core": 1,
  "memory_mib": 4096,
  "opensbi": "fw_dynamic.bin",
  "uboot": "u-boot.bin",
  "network": { "mac": "02:52:56:64:00:10", "router_ip": "127.0.0.1", "router_port": 26050 },
  "disks": [
    { "file": "system.img", "size_gib": 16 }
  ]
}
```

- `model` 是固件从设备树里看到的机器型号。UART、CLINT、PLIC、RTC 和电源控制器属于主板。
- `cores` 指定核心数，`threads_per_core` 指定每核硬件线程数。两项默认为 1，必须是正整数，乘积最多为 32。
- `memory_mib` 是 RAM 容量，以 MiB 为单位。配置允许 64 到 65536，Ubuntu 安装建议使用默认的 4096。多台同时运行时要考虑宿主机可用内存。
- `opensbi` 和 `uboot` 指向目录内的固件。默认文件首次从项目 `firmware/` 复制，之后优先使用该机自己的副本。
- `network` 接入一张 VirtIO 有线网卡。新建时自动生成独立 MAC。只写 `mac` 时默认连接宿主机的 `127.0.0.1:26050`。省略整个 `network` 或设为 `null` 就不安装网卡。详见[虚拟网络](虚拟网络.md)。
- `disks` 按顺序接入 VirtIO 磁盘。第一项是可写系统盘。安装时创建它，平时只打开已有文件。`size_gib` 只在创建时使用，改数字不会缩放已有硬盘或分区。
- 再加一项 `{"file":"data.img","size_gib":4}` 可接入第二块盘。文件不存在时会新建空白盘，需在客机内分区和格式化。已有镜像只需填 `file`，要只读挂载则加 `"read_only":true`。

更改硬件先在 Ubuntu 里用 `sudo poweroff` 关机，编辑配置，再从宿主机启动。客机内的 `sudo reboot` 沿用启动时读入的配置。用不同终端分别启动不同目录即可并行运行。每块可写盘由一个实例独占，关闭程序后锁自动释放。两台机器可共用同一份只读安装介质。

### 核心与硬件线程

一个 hart 是一条独立的指令执行流。每个 hart 都有自己的 PC、整数和浮点寄存器、特权状态、TLB、定时器比较值和中断入口。所有 hart 共用同一块 RAM、时钟和外设。

| cores | threads_per_core | Linux 可调度的逻辑 CPU | 核心分组 |
| --- | --- | --- | --- |
| 1 | 1 | 1 | 核 0 有 CPU 0 |
| 2 | 1 | 2 | 核 0 有 CPU 0，核 1 有 CPU 1 |
| 1 | 2 | 2 | 核 0 有 CPU 0 和 1 |
| 2 | 2 | 4 | 核 0 有 CPU 0 和 1，核 1 有 CPU 2 和 3 |

[设备树的 cpu-map](../internal/machine/dtb.go) 告诉系统哪些 hart 属于同一个核心。模拟器给每个 hart 分配独立的执行状态，2 核各 1 线程与 1 核 2 线程都能同时执行两条指令流。Linux 看到的核心归属不同。这里省略了真实硬件同核线程之间的流水线和缓存竞争。

[整机执行循环](../internal/machine/run.go) 按轮次调度。在 4 个 hart 都就绪的情况下，调用方运行 hart 0，其余 3 个 hart 各用一个可复用的 goroutine。Go 负责将它们调度到宿主机的核心上。每轮最多执行 16384 步，所有运行中的 hart 结束本轮后，主循环再处理串口和网卡输入。

某个 hart 执行 `WFI` 后会暂停。如果它允许接收的中断已经挂起，调度器会在下一轮开始时唤醒它。例如，其他 hart 可以通过 CLINT 向它发送软件中断。

多 hart 机器每轮开始时会检查所有 hart 已设置的定时器。假如 hart 0 的定时器还剩 7 步就到期，即使它在第一步执行了 `WFI`，hart 1 这一轮也最多执行 7 步。这样调度器就能在定时器到期时检查是否需要唤醒 hart 0。

只有一个 hart 就绪时，调用方直接执行它。此时只有这条指令流访问 RAM，普通读写、原子操作和设备 DMA 都可省去加锁。写入仍会更新页版本。全部等待时，主循环按[虚拟时间](#指令步数和虚拟时间)等待输入或定时器。

并行度受客机可运行任务数量、宿主机核心数和 Go 的 `GOMAXPROCS` 限制。32 是这套固件和内存布局下选用的 hart 上限。测试 64 个 hart 时，OpenSBI 的保护区扩大到 `0x801FFFFF`，而这版 U-Boot 把初始栈放在 `0x80200000` 下方，S 模式的第一次压栈就会触发异常。

在 Ubuntu 中用以下命令查看逻辑 CPU 数量和分组。实测 Ubuntu 22.04.5 自带的 `lscpu -e` 部分列显示为横线，直接读取内核的 `sysfs` 可以看到完整分组。

```sh
nproc
for d in /sys/devices/system/cpu/cpu[0-9]*; do
    echo "${d##*/} 核心 $(cat "$d/topology/core_id") 同核线程 $(cat "$d/topology/thread_siblings_list")"
done
```

例如 2 核各 2 线程的输出如下。

```text
4
cpu0 核心 0 同核线程 0-1
cpu1 核心 0 同核线程 0-1
cpu2 核心 1 同核线程 2-3
cpu3 核心 1 同核线程 2-3
```

可以用 `taskset -c 3 grep Cpus_allowed_list /proc/self/status` 让一条命令只在 CPU 3 上运行。此处的 `3` 是从零开始的逻辑 CPU 编号。

下面的命令在 4 个逻辑 CPU 上各启动一个进程计算 1 到 10000 的和。每行都应得到 `50005000`，输出次序可以不同。

```sh
for c in 0 1 2 3; do
    taskset -c "$c" bash -c 's=0; for ((i=1;i<=10000;i++)); do ((s+=i)); done; echo CPU-$0=$s' "$c" &
done
wait
```

## 准备启动材料

需要 64 位 Go。首次安装时在 Ubuntu 或 WSL 的 Ubuntu 22.04 里准备材料，需要 curl、tar、xz-utils、gzip、dpkg 和 coreutils。Windows 下在项目根目录执行一次。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-uboot.sh
```

[准备脚本](../tools/prepare-uboot.sh)会校验文件并复用已有下载。若 GitHub 或其他站点暂时无法访问，可以手动放好对应的原始包后再运行。

| 来源 | 原始包 | 运行时文件 |
| --- | --- | --- |
| [OpenSBI 1.9](https://github.com/riscv-software-src/opensbi/releases/tag/v1.9) | `firmware/opensbi-1.9-rv-bin.tar.xz` | `firmware/fw_dynamic.bin` |
| [Debian 的 U-Boot 预编译包](https://packages.debian.org/trixie/all/u-boot-qemu/download) | 临时下载 `u-boot-qemu_2025.01-3+deb13u1_all.deb`，提取 `qemu-riscv64_smode` | `firmware/u-boot.bin` |
| [Ubuntu Server 22.04.5](https://cdimage.ubuntu.com/releases/jammy/release/) | `images/ubuntu-22.04.5-live-server-riscv64.img.gz` | `images/jammy-live-server-riscv64.raw`，仅安装时用 |

这里的 `.raw` 和 `.img` 都是按扇区存储的原始磁盘文件。解压下载包就得到 `jammy-live-server-riscv64.raw`，相当于制作好的安装 U 盘。`system.img` 由模拟器在首次安装时新建，起初全是零，安装器会把分区表、引导文件和 Ubuntu 写到这块盘里。

U-Boot 包名里的 qemu 表示预编译时选择的虚拟主板。项目使用自己的 Go 模拟器运行这些 RISC-V 机器码，启动时不依赖 QEMU 或 WSL。

## 安装 Ubuntu

```powershell
go run . vms/ubuntu images/jammy-live-server-riscv64.raw
```

默认在 `vms/ubuntu/` 中新建 `system.img`，已有系统盘时拒绝覆盖。若上次中断后只留下空白盘，重新安装可选择新目录。第二个参数也能传入含 RISC-V EFI 引导分区的混合 ISO。当前模拟的是只读块设备，纯光驱镜像和其他 CPU 架构的引导文件无法直接使用。

| 客机看到的磁盘 | 宿主机文件 | 权限与用途 |
| --- | --- | --- |
| `vda` | `jammy-live-server-riscv64.raw` | 只读，约 3.14 GiB，含官方安装程序 |
| `vdb` | `system.img` | 读写，新建 16 GiB，交给安装器分区 |
| `vdc` | 可选的配置内第二块磁盘 | 由配置决定，例如只读的 NoCloud 自动安装配置盘 |

1. 在 GRUB 菜单选择 **Try or Install Ubuntu Server**。安装盘为只读，U-Boot 尝试写入 `ubootefi.var` 时可能提示 `Failed to persist EFI variables`。如果随后出现 GRUB 菜单，可以继续。
2. 等待串口中的 [Ubuntu Server 官方安装程序](https://discourse.ubuntu.com/t/ubuntu-installation-on-a-risc-v-virtual-machine-using-a-server-install-image-and-qemu/27636) 显示 `Serial` 界面。选 `Continue in rich mode` 或 `Continue in basic mode` 后选择语言。本机用原版安装盘测试时，约 1 小时 31 分钟到达语言选择页，后面仍需等待安装。已启动路由器时可选择 DHCP，也可以离线安装。推荐 Ubuntu Server (minimized)，可减少写盘量。
3. 选择 **16 GiB 的新盘**。选择整盘安装并取消 LVM，可得到简单的 GPT、EFI 系统分区和 ext4 根分区。核对目标和分区摘要后再确认写入。
4. 设置用户名、主机名和密码。安装完成后按屏幕提示重启。模拟器收到重启请求后会断开由第二个参数指定的安装盘，保留配置中的磁盘。若选关机，则下次直接执行 `go run .`。

单独启动时系统盘通常从 `vdb` 变为 `vda`。Ubuntu 使用 UUID 查找根分区，所以不依赖盘符。每次启动由引导程序读取盘上的内核和 initrd，不用在 Windows 里另存一份 Linux 内核。

### 从空白盘到首次登录

在这台 i5-14600KF 上，用 Go 模拟器、1 核 1 线程和 4 GiB RAM 做了一次离线安装。官方安装器从额外的只读 NoCloud 盘取得自动应答，向全新 16 GiB 硬盘安装最小系统。从上电到安装结束并关机约 6 小时 4 分钟。手动安装时按屏幕提示操作即可，无需应答盘。

移除安装镜像和应答盘，仅接入系统盘，在 GRUB 按 Enter。从上电到第一次看到 `login:` 约 14 分 15 秒。登录后确认是 `riscv64` 的 Ubuntu 22.04.5，内核为 `6.8.0-41-generic`。首次初始化结束后，`systemctl is-system-running` 返回 `running`，`systemctl --failed` 显示 0 个失败单元。

这次在安装器已报告完成、开始关机后看到 `Failed unmounting /cdrom` 和 loop 设备仍忙的提示。随后出现 `Power down`，新盘能独立启动。遇到同样提示时，先等关机结束，再用 `lsblk -f` 检查新盘上的 EFI 分区和根分区。

## 更新内核

离线时，可以在宿主机用[更新盘脚本](../tools/prepare-kernel.sh)从 Ubuntu 的 jammy-updates 仓库下载配套的 RISC-V 内核和模块。脚本使用临时 APT 配置和 Ubuntu 归档密钥，创建一块 256 MiB 的 ext4 数据盘。需要 Ubuntu 的 apt、ubuntu-keyring、ca-certificates 及 e2fsprogs。

先在客机中关机，备份重要文件，然后在宿主机执行。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-kernel.sh vms/ubuntu
```

脚本会把 `kernel-update.img` 放进这台机器的目录。保留原有系统盘条目，在 `config.json` 的 `disks` 数组末尾追加以下对象，注意在前一项后补上逗号。

```json
{ "file": "kernel-update.img", "read_only": true }
```

执行 `go run . vms/ubuntu`。在 Ubuntu 中确认 `kernel-update` 是只读数据盘，再由客机安装软件包并[更新 GRUB](https://manpages.ubuntu.com/manpages/jammy/en/man8/update-grub.8.html)。

```sh
lsblk -f
sudo mount -o ro LABEL=kernel-update /mnt
sudo apt install --no-install-recommends /mnt/linux-*.deb
sudo update-grub
sudo umount /mnt
sudo poweroff
```

关机后从配置中移除更新盘条目。重新执行 `go run . vms/ubuntu`，登录后用 `uname -r` 检查版本。保留旧内核，便于从 GRUB 的 Advanced options 回退。更新盘使用后可以移走，下一次升级再重新制作。

## 上电时的内存布局

[机器入口](../internal/machine/boot.go)把固件和 U-Boot 放入 RAM，生成 [DTB](../internal/machine/dtb.go)，然后从 M 模式开始执行。

| 物理地址 | 用途 |
| --- | --- |
| `0x80000000` | RAM 起点和 OpenSBI 第一条指令 |
| `0x80100000` | a2 指向的 fw_dynamic_info，指定下一阶段的地址和权限 |
| `0x80200000` | U-Boot 入口，OpenSBI 切换到 S 模式后跳到这里 |
| `0x17FE00000` | 默认 4 GiB 内存时 a1 指向这里，RAM 顶部预留 2 MiB 存放设备树 |

每个 hart 的 a0 保存自己的编号，a1 和 a2 指向相同的设备树与启动参数。OpenSBI 让 hart 0 继续执行 U-Boot，其余 hart 等待内核唤醒。U-Boot 读取设备树并初始化 VirtIO，通过 EFI 服务运行磁盘上的 GRUB。内核地址、内核命令行和 initrd 由盘上的引导配置决定。

## 总线究竟模拟了什么

软件只需要能观察到地址和读写的结果。总线负责选择目标设备。真实硬件中的时钟、握手和仲裁时序在当前模型中省略。

```text
CPU 取指、加载或存储
        │
        ├─ Bare 或 Sv39 页表转换
        ├─ PMP 物理权限检查
        ▼
      物理总线
        ├─ 0x00100000   关机和重启寄存器
        ├─ 0x00101000   RTC 实时时钟，IRQ 11
        ├─ 0x02000000   CLINT 定时器和软件中断
        ├─ 0x0C000000   PLIC 外部中断控制器
        ├─ 0x10000000   UART 串口，IRQ 10
        ├─ 0x10001000   第一块 VirtIO 磁盘，IRQ 1
        ├─ 0x10009000   VirtIO 有线网卡，IRQ 9
        └─ 0x80000000   RAM 起点
```

这些地址参考 [QEMU virt 的布局](https://github.com/qemu/qemu/blob/master/hw/riscv/virt.c)。4 GiB RAM 的范围是 `0x80000000` 到 `0x17FFFFFFF`，两端都包括。低地址的外设不会占用这段 RAM。设备树把同一组参数告诉固件和 Linux，程序不用自己猜外设在哪。

同一条 `SB` 指令写入不同的物理地址，会产生不同的效果。把 65 写入 `0x80000020` 会修改 RAM 中的一个字节，写入 `0x10000000` 则会从串口发出字符 A。可以沿 [access.go](../internal/cpu/access.go) → [mmu.go](../internal/cpu/mmu.go) → [bus.go](../internal/machine/bus.go) → [uart.go](../internal/machine/uart.go) 追踪写入过程。

键盘输入经终端送入 UART。启用接收中断后，PLIC 通知 CPU。CPU 根据委托和中断使能位决定是否跳到 `stvec`。内核取走字节、通知 PLIC 处理完成，再通过 `SRET` 恢复权限和 PC。

### 多个 hart 怎样共享内存

[共享 RAM](../internal/memory/shared.go) 按 4 KiB 物理页分组。不同组可以同时访问，同一组的读写由锁保护。每页都有独立的版本号。以两个 hart 同时给一个数加 1 为例，普通加载和存储之间可能穿插另一个 hart 的写入。`AMOADD.D` 则在一次持锁期间读出旧值、计算并写回，两次加法都会生效。

- [LR/SC](../internal/cpu/rv64a.go) 在多 hart 机器上记录物理地址、宽度和页版本。SC 校验这三项，期间同页发生过写入就会失败，软件可以重试。多个 hart 同时执行时，校验和写回共用一把锁。单 hart 机器用整块内存的写入计数。
- [Sv39 查表](../internal/cpu/mmu.go) 设置 A/D 位前会再次核对原页表项，遇到并发修改就重新查表。
- MMIO 访问共用设备锁，保护中断控制器和设备寄存器。VirtIO 的 DMA 描述符可以指向任意物理页。多个 hart 并行时，设备按固定顺序锁住所有内存组，处理完这一批请求后释放。大块磁盘请求可能使其他 hart 暂时等待。

### 磁盘是怎样接入的

驱动在 RAM 中放好请求头、数据缓冲区和完成状态的地址，再通过 MMIO 通知磁盘。设备检查缓冲区范围并读写镜像，更新完成队列，最后经 PLIC 提醒 CPU。用 [块设备测试](../internal/virtio/block_test.go) 可以单独观察读写、只读保护和越界处理。当前支持 [VirtIO 1.x](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html) 的单个分离式队列，扇区为 512 字节。

每块盘有独立的队列、寄存器窗口、序列号和中断。第 n 块盘的窗口从 `0x10001000 + n × 0x1000` 开始，IRQ 为 n + 1，n 从 0 开始。最多接入八块盘，包括只读介质。分区表由 U-Boot、GRUB 和 Linux 读取。Go 只提供整盘扇区读写。

## 运行速度

### 指令步数和虚拟时间

这台机器使用 Go 解释器，计时思路与 [QEMU 的 icount](https://www.qemu.org/docs/master/devel/tcg-icount.html) 相似。设备树的 `timebase-frequency` 为 1 GHz，表示计时器每个刻度是 1 纳秒。这个数字不代表宿主机每秒能解释十亿条 RISC-V 指令。

- 各 hart 独立计步，整机的 `mtime` 按本轮进度最大的 hart 前进。比如两个 hart 同时走了 1000 步和 700 步，虚拟时间经过 1000 纳秒。读取 `time`、访问外设、采样中断和结束本轮时同步进度。
- 本机把每个执行步记为一个周期。默认情况下，普通指令完成后，`mcycle` 和 `minstret` 各加一。进入中断或同步异常时只有 `mcycle` 加一。例如执行 `ECALL` 会进入陷阱，这条指令不计入 `minstret`。两个计数器可通过 `mcountinhibit` 分别暂停。详见 [RISC-V 计数器规范](https://docs.riscv.org/reference/isa/v20260120/unpriv/counters.html)和[机器级 CSR](https://docs.riscv.org/reference/isa/priv/machine.html)。
- 全部 hart 进入 `WFI` 时，整机检查是否已有可唤醒的中断，再算出到最近的 CLINT 定时器或 RTC 闹钟还有多久。主循环最多等 10 毫秒。串口或网络输入可以提前唤醒，时钟按实际等待时间推进，上限为本次预算。
- 假设解释器每秒执行 5000 万步，客机循环读 `time` 忙等 1 毫秒，就要执行约 100 万步，现实中可能要等 20 毫秒。如果全部 hart 都进入 `WFI` 等这 1 毫秒，宿主机可以直接等待事件。

外设对时序的依赖各有不同。Linux 用 CLINT 定时器安排调度和超时，RTC 以开机时的宿主机时间为起点，随后跟随虚拟时间。磁盘收到队列通知后同步访问文件，UART 把输出缓冲到轮末，这两者都省略了真实设备的传输时延。虚拟网卡在后台通过宿主机 TCP 收发，连接超时使用宿主机时间。随意加快虚拟时钟，可能让客机先判定超时，后台服务还没完成工作。

[U-Boot 的倒计时](https://docs.u-boot.org/en/latest/usage/environment.html#list-of-environment-variables)由设备树设为 0，GRUB 的等待时间由系统盘决定，若已设为 0 会自动进入内核。

只有一个 hart 就绪时，它可以直接从 RAM [取指](../internal/cpu/step.go)。多个 hart 同时执行时，每个 hart 最多保留 16 个 4 KiB 物理页的副本。取指前核对页版本，其他 hart 或 DMA 改写后会重新读取。执行 `SFENCE.VMA`、切换页表或修改 PMP 权限时，当前执行页的映射随 TLB 一同失效。下次取指要重新检查权限。

16 位压缩编码预先[展开并译码](../internal/cpu/decode.go)，所有 hart 共用一张表。32 位指令按 PC 缓存，命中时也会核对机器码。外设中断线在每轮开始、访问设备和定时器到期时重新采样，CPU 每一步仍检查待处理中断。

### 整数指令执行优化

[执行循环](../internal/cpu/step.go)直接从已验证的代码页取指，遇到换页、页末或代码改写才单独处理。[整数指令表](../internal/cpu/rv64i.go)把加法、比较、分支等运算直接写在对应指令旁，减少每一步的间接调用。两版都使用 Go 解释器，沿用同一套固件、磁盘引导流程和虚拟时钟频率。

在 Windows、i5-14600KF 上用 Go 1.27.1 和 `-pgo=off` 编译。每次启动都使用同一份已安装的 Ubuntu 22.04.5 系统盘的新副本，内核为 `6.8.0-149-generic`，内存为 4 GiB，每核 1 线程，网卡使用 DHCP。同一配置固定使用相同的宿主机逻辑 CPU，`GOMAXPROCS` 等于 hart 数。第一轮先跑旧版，第二轮先跑新版。

| 宿主机计时 | 旧版 `626049f` | 优化后 | 耗时减少 |
| --- | ---: | ---: | ---: |
| 1 个 hart，启动到登录提示 | 415.4 秒 | 327.8 秒 | 21.1% |
| 4 个 hart，启动到登录提示 | 380.6 秒 | 309.5 秒 | 18.7% |
| 1 个 hart，1 个求和任务 | 5.50 秒 | 4.76 秒 | 13.5% |
| 4 个 hart，4 个并发求和任务 | 8.95 秒 | 7.79 秒 | 13.0% |

启动从创建进程计到串口显示 `login:`，取两次平均值。[求和任务](#核心与硬件线程)在每个逻辑 CPU 上各跑一个 Bash 进程，计到全部完成并返回提示符，每次开机测三次，取六次的中位数。四个 hart 的总工作量是单 hart 的四倍，比较优化前后时应看同一行。

另用官方安装镜像启动到 GRUB 出现 `Try or Install Ubuntu Server`，单 hart 各测五次，中位数从 3.205 秒降到 2.313 秒。这个时间只覆盖进入菜单前的步骤。启动样本较少，宿主机负载和缓存也会影响结果，无法据此推算完整安装需要多久。

用 32 个 hart 单独验证功能。Ubuntu 报告 CPU 0～31 全部在线，系统状态为 `running`，网卡取得 DHCP 地址。32 个求和进程分别得到 `50005000`，随后正常关机。

### 四个 hart 的并行实测

在 Windows 的 i5-14600KF 上，用同一份 Ubuntu 22.04.5 系统盘的两份副本，分别运行原来的轮流调度版本和并行版本。客机都是 2 核、每核 2 线程、4 GiB RAM，内核为 `6.8.0-149-generic`。两个进程先后固定到同一组 4 个宿主机逻辑 CPU，分别位于 4 个性能核上。`GOMAXPROCS=4`，编译时关闭 PGO。

| 宿主机测量项 | 轮流执行 | 并行执行 |
| --- | ---: | ---: |
| 启动进程到出现 `login:`，各测一次 | 434.82 秒 | 390.58 秒 |
| [四个 Bash 求和任务](#核心与硬件线程)全部完成，连续三次 | 22.6、23.0、23.9 秒 | 8.4、9.0、9.3 秒 |
| 三次任务耗时中位数 | 23.0 秒 | 9.0 秒 |
| 执行求和任务时平均占用的宿主机逻辑 CPU 数 | 0.99 | 3.32 |

四个进程分别绑定到客机 CPU 0～3，每次都得到四个 `50005000`。并行版本三次共经过 26.79 秒，模拟器进程累计消耗 88.86 秒 CPU 时间，平均使用约 3.32 个逻辑 CPU。按中位数计算，这组任务加速约 2.56 倍。开机过程有大量顺序执行的代码，耗时还会受宿主机负载和缓存影响。

### 压缩指令优化时的单 hart 启动记录

在 i5-14600KF 上，用一份已安装的 Ubuntu 22.04.5 系统盘副本先后开机两次，配置为 1 个 hart、4 GiB RAM 和 VirtIO 网卡，内核为 `6.8.0-149-generic`。关闭 PGO，从进入整机执行循环计时到串口出现 `login:`，同时用 Go 的 CPU 性能分析器采样。

| 测量项 | 调整前 | 预先译码压缩指令、修正空闲计时后 |
| --- | ---: | ---: |
| 宿主机实际耗时 | 518.95 秒 | 440.70 秒 |
| 虚拟时钟经过 | 27.51 秒 | 27.50 秒 |
| 整机执行步数 | 263.39 亿 | 263.20 亿 |
| 平均每秒执行步数 | 5075 万 | 5972 万 |
| 磁盘请求累计处理时间 | 350 毫秒 | 343 毫秒 |
| 串口写入宿主机日志 | 19 毫秒 | 25 毫秒 |
| 所有 hart 空闲时的等待 | 1.29 秒 | 1.30 秒 |

调整前，反复展开压缩指令占 CPU 采样的 14.0%。改为共用约 1 MiB 的查找表后，这部分工作只在进程初始化时做一次。调整后的模拟器进程平均用了约 0.98 个宿主 CPU 核心。`CPU.Step` 及其调用占 CPU 采样的 88.3%，包括取指、执行、地址转换和访存。外设中断信号汇总约占 0.08%。这些比例衡量 CPU 开销，表中的等待时间则按宿主机实际经过的时间计算。

两次相差约 78 秒。第二次还换了路由器网段和 DHCP 配置，系统盘经过了一次正常关机，宿主机缓存和负载也可能不同。这个结果只描述这两次开机，不能直接推算安装、持续写盘或大量终端输出的耗时。

### 减少引导等待

已安装的系统可以在客机中调整 [GRUB 的终端和倒计时](https://www.gnu.org/software/grub/manual/grub/grub.pdf#page=32)，继续通过 EFI 引导，默认直接选择第一项。以下文件名用于新配置，如果已经有对应选项，修改原有设置即可。

```sh
sudo tee /etc/default/grub.d/99-rv64.cfg >/dev/null <<'EOF'
GRUB_TERMINAL=console
GRUB_TIMEOUT_STYLE=hidden
GRUB_TIMEOUT=0
GRUB_RECORDFAIL_TIMEOUT=2
EOF
sudo update-grub
```

要从菜单中选择旧内核，把 `GRUB_TIMEOUT_STYLE` 设为 `menu`，`GRUB_TIMEOUT` 改成正数，再执行 `sudo update-grub`。安装镜像自带的菜单仍可按 Enter 立即启动。

还可以让 [initramfs-tools](https://manpages.ubuntu.com/manpages/jammy/en/man5/initramfs.conf.5.html) 只收集当前机器需要的模块。推荐在安装新内核前设置，保留旧内核和原有 initrd 以便回退。

```sh
echo MODULES=dep | sudo tee /etc/initramfs-tools/conf.d/rv64
```

下次安装内核会自动按这个设置生成 initrd。若要更新当前内核的 initrd，可运行 `sudo update-initramfs -u -k "$(uname -r)"`。更换磁盘控制器前需重新检查所需驱动。本机上原始 6.8.0-41 的 initrd 约 112 MiB，使用该设置生成的 6.8.0-149 的 initrd 约 57 MiB。
