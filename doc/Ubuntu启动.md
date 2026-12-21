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

进入 GRUB 后按 Enter 可立即启动选中项。出现 `login:` 后用安装时创建的用户登录，输入密码时没有回显。通过 `-autoinstall` 安装的机器见[登录与 SSH](#登录与-ssh)。要给已有系统安装图形界面，见 [Ubuntu 桌面](Ubuntu桌面.md)。用下面的命令确认内核、系统、磁盘和启动参数。

```sh
uname -r
dpkg --print-architecture
cat /etc/os-release
lsblk -o NAME,SIZE,RO,PTTYPE,FSTYPE,MOUNTPOINTS
cat /proc/cmdline
cat /proc/1/comm
```

`sudo reboot` 会重启虚拟机。用 `sudo poweroff` 正常关机，等待串口显示 `Power down` 并退回宿主机。终端的 Ctrl+C 交给客机处理，Ctrl+] 强制退出，未同步的写入可能丢失。同一个系统盘同一时间只交给一个实例写入。

客机请求重启时，[主循环](../internal/vm/boot.go)先关闭设备并回收旧 RAM，再分配新 RAM。在 Windows 上给客机配置 4 GiB 内存，连续两次从 GRUB 重启，三次显示菜单时宿主进程的私有内存均约 4.06 GiB。调整前第二次显示菜单时曾达到 8.07 GiB。

如果启动时看到 `pm_power_off already claimed for sbi_srst_power_off`，接着出现 `syscon-poweroff ... error -16`，说明内核已经通过 SBI 接管关机，第二个[关机驱动](https://github.com/torvalds/linux/blob/v6.8/drivers/power/reset/syscon-poweroff.c)注册时发现入口已占用。这种情况下仍可用 `sudo poweroff` 正常关机。

## 虚拟机目录与配置

命令格式是 `go run . [-jit] [-autoinstall] [虚拟机目录 [安装镜像]]`。开关写在目录前面。命令行的安装镜像路径相对于当前工作目录，配置里的文件路径相对于虚拟机目录。路径中有空格时用双引号括起来。

| 操作 | 命令 |
| --- | --- |
| 启动默认机器 | `go run .` |
| 启动指定机器 | `go run . vms/ubuntu` |
| 本次启用 JIT | `go run . -jit vms/ubuntu` |
| 自动安装，使用默认镜像 | `go run . -autoinstall vms/lab` |
| 自动安装，指定镜像路径 | `go run . -autoinstall=true vms/lab2 images/jammy-live-server-riscv64.raw` |
| 手动安装 | `go run . vms/manual images/jammy-live-server-riscv64.raw` |
| 启动第二台机器 | `go run . vms/lab` |

没有配置时，模拟器会在首次安装时生成下面的 `config.json`。也可以先建目录并手写配置，再执行安装命令。

```json
{
  "model": "MyRV64",
  "cores": 1,
  "threads_per_core": 1,
  "svade": true,
  "jit": false,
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
- `cores` 指定核心数，`threads_per_core` 指定每核硬件线程数。两项默认为 1，必须是正整数，乘积最多为 64。实际在线数量还受[客机内核](#核心与硬件线程)限制。
- `jit` 默认关闭，使用解释器。Windows 和 Linux 的 amd64 宿主机可设为 `true` 启用即时编译。命令行的 `-jit` 或 `-jit=false` 只覆盖本次启动。
- `display` 和 `sound` 分别配置[图形与声音](图形与声音.md)，省略时沿用串口控制台。要使用图形登录界面，还需在 Ubuntu 中[安装桌面环境](Ubuntu桌面.md)。
- `svade` 决定页表的访问位 A 和脏位 D 由谁更新。默认和缺省均为 `true`，遇到缺失的标志时触发缺页异常，由 Linux 处理。设为 `false` 可恢复硬件自动更新，设备树也会去掉 Svade 声明。后一种配置不满足 [RVA20S64 的 Svade 要求](RVA20.md)。
- `memory_mib` 是 RAM 容量，以 MiB 为单位。配置允许 64 到 65536，Ubuntu 安装建议使用默认的 4096。多台同时运行时要考虑宿主机可用内存。
- `opensbi` 和 `uboot` 指向目录内的固件。默认文件首次从项目 `firmware/` 复制，之后优先使用该机自己的副本。
- `network` 接入一张 VirtIO 有线网卡。新建时自动生成独立 MAC。只写 `mac` 时默认连接宿主机的 `127.0.0.1:26050`。省略整个 `network` 或设为 `null` 会移除连接路由器的网卡。`isolated_nics` 为其他系统提供无外部连接的独立接口，Ubuntu 无需设置。详见[虚拟网络](虚拟网络.md)。
- `disks` 按顺序接入 VirtIO 磁盘。第一项是可写系统盘。安装时创建它，平时只打开已有文件。`size_gib` 只在创建时使用，改数字不会缩放已有硬盘或分区。
- 再加一项 `{"file":"data.img","size_gib":4}` 可接入第二块盘。文件不存在时会新建空白盘，需在客机内分区和格式化。已有镜像只需填 `file`，要只读挂载则加 `"read_only":true`。

更改硬件先在 Ubuntu 里用 `sudo poweroff` 关机，编辑配置，再从宿主机启动。客机内的 `sudo reboot` 沿用启动时读入的配置。用不同终端分别启动不同目录即可并行运行。每块可写盘由一个实例独占，关闭程序后锁自动释放。两台机器可共用同一份只读安装介质。

### 核心与硬件线程

一个 hart 是一条独立的指令执行流。每个 hart 都有自己的 PC、整数、浮点和向量寄存器、特权状态、TLB、定时器比较值和中断入口。所有 hart 共用同一块 RAM、时钟和外设。

| cores | threads_per_core | Linux 可调度的逻辑 CPU | 核心分组 |
| --- | --- | --- | --- |
| 1 | 1 | 1 | 核 0 有 CPU 0 |
| 2 | 1 | 2 | 核 0 有 CPU 0，核 1 有 CPU 1 |
| 1 | 2 | 2 | 核 0 有 CPU 0 和 1 |
| 2 | 2 | 4 | 核 0 有 CPU 0 和 1，核 1 有 CPU 2 和 3 |

[设备树的 cpu-map](../internal/machine/dtb.go) 告诉系统哪些 hart 属于同一个核心。模拟器给每个 hart 分配独立的执行状态，2 核各 1 线程与 1 核 2 线程都能同时执行两条指令流。Linux 看到的核心归属不同。这里省略了真实硬件同核线程之间的流水线和缓存竞争。

[整机执行循环](../internal/machine/run.go) 按轮次调度。主循环运行第一个就绪的 hart，其余就绪的 hart 各用一个可复用的 goroutine。例如 hart 0 正在休眠时，主循环可以直接运行 hart 1。每个 hart 每轮最多执行 65536 步，定时器到期或执行 `WFI` 可以提前结束。主循环在轮次之间处理串口和网卡输入。增加每轮步数能减少同步次数，也会增加外部输入等待下一轮的时间。

某个 hart 执行 `WFI` 后会暂停。如果它允许接收的中断已经挂起，调度器会在下一轮开始时唤醒它。例如，其他 hart 可以通过 CLINT 向它发送软件中断。

多 hart 机器每轮开始时会检查所有 hart 已设置的定时器。假如 hart 0 的定时器还剩 7 步就到期，即使它在第一步执行了 `WFI`，hart 1 这一轮也最多执行 7 步。若 hart 0 在轮内才设置新的定时器并休眠，其他 hart 可能仍按原预算执行，唤醒检查会等到下一轮。

只有一个 hart 就绪时，调用方直接执行它。此时只有这条指令流访问 RAM，普通读写、原子操作和设备 DMA 都可省去加锁。写入仍会更新页版本。全部等待时，主循环按[虚拟时间](#指令步数和虚拟时间)等待输入或定时器。

并行度受客机可运行任务数量、宿主机核心数和 Go 的 `GOMAXPROCS` 限制。配置 `64 × 1` 或 `32 × 2` 时，OpenSBI 会报告 64 个 hart。Linux 编译选项 `CONFIG_NR_CPUS` 决定内核最多能管理多少个逻辑 CPU。Ubuntu 22.04.5 的 `6.8.0-149-generic` 内核将它设为 32，配置 64 个 hart 时仍只启用 CPU 0～31。可以在客机里查看上限和在线列表。

```sh
grep '^CONFIG_NR_CPUS=' "/boot/config-$(uname -r)"
cat /sys/devices/system/cpu/online
```

在 Ubuntu 中用以下命令查看逻辑 CPU 数量和分组。实测 Ubuntu 22.04.5 自带的 `lscpu -e` 部分列显示为横线，直接读取内核的 `sysfs` 可以看到完整分组。

```sh
nproc
for d in /sys/devices/system/cpu/cpu[0-9]*; do
    echo "${d##*/} 核心 $(cat "$d/topology/core_id") 同核线程 $(cat "$d/topology/thread_siblings_list")"
done
```

Linux [把启动 hart 编为逻辑 CPU 0](https://github.com/torvalds/linux/blob/v6.17/arch/riscv/kernel/smp.c#L45-L50)。如果 OpenSBI 选中了其他 hart，逻辑 CPU 编号就可能与硬件编号不同。实测一次 `32 × 2` 由 hart 9 引导，CPU 0 的同核线程列表是 `0,9`。做线程绑定时以这次启动的 `thread_siblings_list` 为准。

例如 2 核各 2 线程、由 hart 0 引导时，输出如下。

```text
4
cpu0 核心 0 同核线程 0-1
cpu1 核心 0 同核线程 0-1
cpu2 核心 1 同核线程 2-3
cpu3 核心 1 同核线程 2-3
```

可以用 `taskset -c 3 grep Cpus_allowed_list /proc/self/status` 让一条命令只在 CPU 3 上运行。此处的 `3` 是从零开始的逻辑 CPU 编号。

在这台虚拟机的 Bash 里执行下面的命令，在每个在线逻辑 CPU 上各启动一个进程计算 1 到 10000 的和。每行都应得到 `50005000`，输出次序可以不同。

```sh
count=$(nproc)
for ((c=0; c<count; c++)); do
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

首次安装请选择新目录，或提供一份配置文件并确保系统盘还不存在。两种方式都会只读接入镜像，独占新建系统盘。程序拒绝覆盖已有系统盘。安装中断后请检查原目录里的文件，换新目录可以重新开始。

### 自动安装

```powershell
go run . -autoinstall vms/lab
```

默认镜像是项目准备脚本解压的 `images/jammy-live-server-riscv64.raw`。如果把它移到其他位置，在目录后追加新路径。此功能按 Ubuntu Server 22.04.5 的 RISC-V 菜单和内核路径设计。安装完成前保持终端运行，无需选择语言、确认分区或输入密码。

1. [接入设备](../internal/vm/devices.go)时只向安装器提供三块盘。安装盘 `vda` 和临时应答盘 `vdc` 只读，刚创建的系统盘 `vdb` 可写。配置里的其他盘等重启后才接入。
2. [自动安装代码](../internal/vm/autoinstall.go)把新盘序列号填入[应答模板](../internal/vm/autoinstall.yaml)，生成卷标为 `CIDATA` 的 [NoCloud 配置盘](https://docs.cloud-init.io/en/latest/reference/datasources/nocloud.html)。安装器按序列号选择目标盘，创建 GPT、EFI 和 ext4 根分区。默认系统盘为 16 GiB。
3. 看到 GRUB 的 `Try or Install Ubuntu Server` 后，模拟器通过串口进入 GRUB 命令行，加载镜像里的 `/casper/vmlinux` 和 `/casper/initrd`，加上 [`autoinstall` 启动参数](https://canonical-subiquity.readthedocs-hosted.com/en/latest/howto/autoinstall-quickstart.html)。Ubuntu 官方安装器读取应答配置，离线安装 Ubuntu Server Minimal 和 OpenSSH 服务端。
4. 安装器重启时，模拟器移除两块只读介质，删除临时应答文件，按 `config.json` 接入所有磁盘及网络。系统盘通常变成 `vda`。新系统通过 cloud-init 初始化账号，网卡配置为 DHCP，未启动路由器也能开机。

下次只运行 `go run . vms/lab`。自动安装开关只对本次安装生效，不写入虚拟机配置。

**从空盘实测**　在 i5-14600KF 上用 1 个 hart、4 GiB RAM 和 16 GiB 新盘安装 Ubuntu 22.04.5。上电后约 1 小时 56 分钟自动重启，再过约 9 分 53 秒出现登录提示，全程约 2 小时 6 分钟。此次安装开始于本轮缓存和指令融合优化之前，耗时仅供参考。

重启前安装器提示 `Failed unmounting /cdrom`，随后正常重启并断开安装介质。登录后 `lsblk` 显示 `vda1` 挂载到 `/boot/efi`，`vda2` 挂载到 `/`。原有数据盘作为 `vdb` 恢复接入，内容和配置文件保持不变。两个账号均通过串口登录，`admin` 可用 `sudo` 和 SSH。cloud-init 完成后没有失败的 systemd 单元。

当时关机后只传目录启动，约 4 分 44 秒到登录提示。该系统保留安装时的 `6.8.0-41-generic` 内核和 GRUB 倒计时。下文[性能对照](#纯-go-解释器实测)用的是另一台更新过内核和引导配置的机器。

### 登录与 SSH

| 自动安装的账号 | 初始密码 | 使用方式 |
| --- | --- | --- |
| `admin` | `123456` | 串口或 SSH 登录，可以使用 `sudo` |
| `root` | `123456` | 串口直接登录。[OpenSSH 默认配置](https://man.openbsd.org/sshd_config#PermitRootLogin)禁用 root 的远程密码登录 |

启动[虚拟路由器](虚拟网络.md#启动)，在目标虚拟机内运行 `ip -4 -br addr` 查看地址，运行 `systemctl is-active ssh` 检查服务。在同一虚拟网络的另一台机器执行 `ssh admin@10.77.0.2`，把示例地址换成实际 IP。宿主机上的 `26050` 是网卡接入端口，项目没有将 SSH 端口转发给宿主机。

**固定密码公开且容易猜到，只适合可信实验网络。** 其他接入同一路由器的机器也能访问 SSH。需要修改密码时，以 `admin` 身份执行 `passwd` 和 `sudo passwd root`。已有机器继续使用盘里的账户，日常启动不会重置密码。

### 手动安装

```powershell
go run . vms/manual images/jammy-live-server-riscv64.raw
```

省略 `-autoinstall` 与设置 `-autoinstall=false` 等效。第二个位置参数也能传入含 RISC-V EFI 引导分区的混合 ISO。当前模拟的是只读块设备，纯光驱镜像和其他 CPU 架构的引导文件无法直接使用。

| 客机看到的磁盘 | 宿主机文件 | 权限与用途 |
| --- | --- | --- |
| `vda` | `jammy-live-server-riscv64.raw` | 只读，约 3.14 GiB，含官方安装程序 |
| `vdb` | `system.img` | 读写，新建 16 GiB，交给安装器分区 |
| `vdc` | 可选的配置内第二块磁盘 | 由配置决定，手动分区时留意盘符 |

1. 在 GRUB 菜单选择 **Try or Install Ubuntu Server**。安装盘为只读，U-Boot 尝试写入 `ubootefi.var` 时可能提示 `Failed to persist EFI variables`。如果随后出现 GRUB 菜单，可以继续。
2. 等待串口中的 [Ubuntu Server 官方安装程序](https://discourse.ubuntu.com/t/ubuntu-installation-on-a-risc-v-virtual-machine-using-a-server-install-image-and-qemu/27636) 显示 `Serial` 界面。选 `Continue in rich mode` 或 `Continue in basic mode` 后选择语言。本机用原版安装盘测试时，约 1 小时 31 分钟到达语言选择页，后面仍需等待安装。已启动路由器时可选择 DHCP，也可以离线安装。推荐 Ubuntu Server (minimized)，可减少写盘量。
3. 选择 **16 GiB 的新盘**。选择整盘安装并取消 LVM，可得到简单的 GPT、EFI 系统分区和 ext4 根分区。核对目标和分区摘要后再确认写入。
4. 设置用户名、主机名和密码，按需选择 OpenSSH。安装完成后按屏幕提示重启。模拟器收到重启请求后会断开安装盘，保留配置中的磁盘。若选关机，则下次直接执行 `go run . vms/manual`。

单独启动时系统盘通常从 `vdb` 变为 `vda`。Ubuntu 使用 UUID 查找根分区，所以不依赖盘符。每次启动由引导程序读取盘上的内核和 initrd，不用在 Windows 里另存一份 Linux 内核。

### 能否跳过安装

以下是只读调查。当前程序支持安装到新盘，或从已有的原始系统盘启动。还没有导入云镜像或克隆模板的命令。

| 介质 | 实际检查到的内容 | 直接写到硬盘的结果 |
| --- | --- | --- |
| [Ubuntu 22.04.5 安装镜像](https://cdimage.ubuntu.com/releases/jammy/release/) | 解压后有 EFI 分区和 `Live Media` 分区。`/casper` 里有安装内核、initrd 和多层 SquashFS。 | 复制出另一份安装盘。分区、部署根文件系统、配置引导和账号仍要执行。 |
| 本项目已安装的 `system.img` | GPT、`EFI/BOOT/BOOTRISCV64.EFI`、GRUB 和 ext4 根分区。 | 关机后的独立副本可以沿用现有引导流程，也会复制机器身份和登录信息。 |
| [Jammy RISC-V 云镜像](https://cloud-images.ubuntu.com/releases/jammy/release/) | 抽查 2026-12-13 的 `ubuntu-22.04-server-cloudimg-riscv64.img`。文件头是 QCOW2，虚拟容量 4.5 GiB。根分区有 `/boot/extlinux/extlinux.conf` 和 `6.8.0-149-generic` 内核。EFI 分区的 `EFI/BOOT` 目录为空。 | 需要先用 [qemu-img](https://www.qemu.org/docs/master/tools/qemu-img.html#cmdoption-qemu-img-arg-convert) 转为 raw。本项目尚未验证这份镜像的分区扫描、内核加载及首次启动。 |

**优先考虑已验证的关机模板。** 在宿主机复制模板，可以跳过客机安装器的解压、软件包配置和引导安装。普通复制仍需读写数据，支持稀疏文件或写时复制的文件系统可以进一步减少搬运量。每台机器需要独立的可写盘、新 MAC、主机名、[机器 ID](https://docs.cloud-init.io/en/latest/reference/cli.html#clean) 和 [SSH 主机密钥](https://docs.cloud-init.io/en/latest/reference/modules.html#ssh)。发布模板前还要清除个人文件、凭据和首次启动状态，并验证新实例会重新生成各自的身份。

复制磁盘的逻辑可以通用，来宾系统仍需支持这块虚拟主板。本项目的 U-Boot 包含 [Extlinux](https://docs.u-boot.org/en/latest/develop/bootstd/extlinux.html) 支持。云镜像还要核对分区扫描、设备树、VirtIO 驱动、串口、扩容以及 [NoCloud 首次启动配置](https://docs.cloud-init.io/en/latest/reference/datasources/nocloud.html)。安装器用的 `autoinstall` 应答文件不能直接当作新实例的用户配置。按发行版在宿主机拆解安装介质、手工重做分区和引导，需要逐个维护适配。

### 历史安装记录

早期在这台 i5-14600KF 上，用 Go 模拟器、1 核 1 线程和 4 GiB RAM 做了一次离线安装。当时手工提供了一块只读 NoCloud 盘，安装最小系统后关机，从上电到安装结束约 6 小时 4 分钟。该记录早于 `-autoinstall` 开关和后续性能优化。

移除安装镜像和应答盘，仅接入系统盘，在 GRUB 按 Enter。从上电到第一次看到 `login:` 约 14 分 15 秒。登录后确认是 `riscv64` 的 Ubuntu 22.04.5，内核为 `6.8.0-41-generic`。首次初始化结束后，`systemctl is-system-running` 返回 `running`，`systemctl --failed` 显示 0 个失败单元。

这次在安装器已报告完成、开始关机后看到 `Failed unmounting /cdrom` 和 loop 设备仍忙的提示。随后出现 `Power down`，新盘能独立启动。遇到同样提示时，先等关机结束，再用 `lsblk -f` 检查新盘上的 EFI 分区和根分区。

## 更新内核

离线时，可以在宿主机用[更新盘脚本](../tools/prepare-kernel.sh)从 Ubuntu 的 jammy-updates 仓库下载配套的 RISC-V 内核和模块。脚本使用临时 APT 配置和 Ubuntu 归档密钥，创建一块 256 MiB 的 ext4 数据盘。需要 Ubuntu 的 apt、ubuntu-keyring、ca-certificates 及 e2fsprogs。

先在客机中关机，备份重要文件，然后在宿主机执行。

```powershell
wsl.exe -d Ubuntu-22.04 --exec bash tools/prepare-kernel.sh vms/ubuntu
```

**在独立副本上测试 64 个 hart**　如果原内核只支持 32 个逻辑 CPU，可以在上面命令末尾加 `--noble-6.17`。这个选项从 Ubuntu 24.04 的 `noble-updates` 下载 `linux-image-generic-6.17` 指定的 RISC-V 内核和模块。在 22.04 中试用属于跨版本安装，后续的安全更新和模块兼容性需要单独核对。脚本不修改宿主机或客机的软件源。

实测 Ubuntu 22.04.5 副本使用 `6.17.0-38-generic`（`CONFIG_NR_CPUS=512`）、2 GiB 内存，分别以 `64 × 1` 运行解释器、以 `32 × 2` 启用 JIT。两次均通过 U-Boot 和 GRUB 启动，`nproc` 输出 64，CPU 0～63 全部在线。DHCP 分配成功，SSH 服务处于活动状态。每个逻辑 CPU 分别绑定一个[求和任务](#核心与硬件线程)，64 个进程都得到 `50005000`，随后正常关机。

多 hart 启动时可能看到 `rdtime lacks granularity`。[Linux 6.17 的非对齐访存测速](https://github.com/torvalds/linux/blob/v6.17/arch/riscv/kernel/unaligned_access_speed.c)会取多次拷贝的最短耗时。模拟器的各个 hart 共用时钟，同一轮内两次读数可能相同。此时内核放弃该项测速，仍可通过 `/sys/devices/system/cpu/online` 确认上线数量。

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
| `0x80000000` | RAM 起点，1～32 个 hart 时也是 OpenSBI 入口 |
| `0x80100000` | a2 指向的 fw_dynamic_info，指定下一阶段的地址和权限 |
| `0x80200000` | U-Boot 入口，OpenSBI 切换到 S 模式后跳到这里 |
| `0x80400000` | 33～64 个 hart 使用默认固件时的 OpenSBI 入口 |
| `0x17FE00000` | 默认 4 GiB 内存时 a1 指向这里，RAM 顶部预留 2 MiB 存放设备树 |

每个 hart 的 a0 保存自己的编号，a1 和 a2 指向相同的设备树与启动参数。固件首选 hart 0 做重定位。OpenSBI 会[另行选出一个 hart](https://github.com/riscv-software-src/opensbi/blob/v1.9/lib/sbi/sbi_init.c#L562-L574) 执行 U-Boot，其余 hart 等待内核唤醒。因此日志中的 `Boot HART ID` 可能大于 0。U-Boot 读取设备树并初始化 VirtIO，通过 EFI 服务运行磁盘上的 GRUB。内核地址、内核命令行和 initrd 由盘上的引导配置决定。

[U-Boot 的初始栈顶](https://github.com/u-boot/u-boot/blob/v2025.01/configs/qemu-riscv64_smode_defconfig#L4-L5) 固定在 `0x80200000`，第一次压栈写入 `0x801FFFF8`。64 个 hart 时 OpenSBI 1.9 需要 2 MiB 的 PMP 保护区。模拟器把[可重定位的 OpenSBI](https://github.com/riscv-software-src/opensbi/blob/v1.9/firmware/fw_base.S#L70-L89) 放在 U-Boot 之后的首个 2 MiB 对齐地址，给栈留出空间。已有虚拟机可沿用原来的固件文件。若自行更换固件，超过 32 个 hart 时请使用支持重定位的 `fw_dynamic.bin`。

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

宿主终端的键盘输入送入 UART。启用接收中断后，PLIC 通知 CPU。CPU 根据委托和中断使能位决定是否跳到 `stvec`。内核取走字节、通知 PLIC 处理完成，再通过 `SRET` 恢复权限和 PC。[图形控制台](图形与声音.md)则通过 VirtIO Input 发送按键和指针事件。

### 多个 hart 怎样共享内存

[共享 RAM](../internal/memory/shared.go) 把 4 KiB 物理页分到 1024 组。分组时同时使用页号的高位和低位，减少固定间距的栈或缓冲区碰巧争用同一把锁。每页仍有独立的版本号。只有一个 hart 就绪时可以省去加锁，写入仍会让旧的取指副本失效。

两个 hart 同时给一个数加 1 时，普通加载和存储之间可能穿插另一个 hart 的写入。`AMOADD.D` 在一次持锁期间读出旧值、计算并写回，两次加法都会生效。

- [LR/SC](../internal/cpu/rv64a.go) 使用自然对齐的 64 字节保留区域。举例来说，LR 读取 `0x80001000` 后，写入 `0x8000103F` 会让 SC 失败，写入 `0x80001100` 则没有影响。SC 还要匹配 LR 的物理地址和宽度。并行时，校验和写回共用一把锁。
- [Sv39 查表](../internal/cpu/mmu.go)默认在 A 为零或写入时 D 为零的情况下触发对应的取指、读或写缺页异常。关闭 Svade 后，硬件更新前会再次核对原页表项，遇到并发修改就重新查表。
- MMIO 访问共用设备锁。VirtIO 读写队列时短暂锁住对应页组。传输数据时，只按组号顺序锁住该请求的缓冲区涉及的页组，重叠范围共用一把锁。设备按实际写入范围更新取指页版本、清除重叠的保留，最后通知驱动请求已完成。

### 磁盘是怎样接入的

驱动在 RAM 中放好请求头、数据缓冲区和完成状态的地址，再通过 MMIO 通知磁盘。设备检查缓冲区范围并读写镜像，更新完成队列，最后经 PLIC 提醒 CPU。用 [块设备测试](../internal/virtio/virtio_test.go) 可以单独观察读写、只读保护和越界处理。当前支持 [VirtIO 1.x](https://docs.oasis-open.org/virtio/virtio/v1.2/virtio-v1.2.html) 的单个分离式队列，扇区为 512 字节。

每块盘有独立的队列、寄存器窗口、序列号和中断。第 n 块盘的窗口从 `0x10001000 + n × 0x1000` 开始，IRQ 为 n + 1，n 从 0 开始。最多接入八块盘，包括只读介质。分区表由 U-Boot、GRUB 和 Linux 读取。Go 只提供整盘扇区读写。

## 运行速度

### 指令步数和虚拟时间

解释器和 JIT 使用相同的虚拟时钟，计时思路与 [QEMU 的 icount](https://www.qemu.org/docs/master/devel/tcg-icount.html) 相似。设备树的 `timebase-frequency` 为 1 GHz，表示计时器每个刻度是 1 纳秒。这个数字不代表宿主机每秒能执行十亿条 RISC-V 指令。

- 各 hart 独立计步，整机的 `mtime` 按本轮进度最大的 hart 前进。比如两个 hart 同时走了 1000 步和 700 步，虚拟时间经过 1000 纳秒。读取 `time`、访问外设、采样中断和结束本轮时同步进度。
- 本机把每个执行步记为一个周期。默认情况下，普通指令完成后，`mcycle` 和 `minstret` 各加一。进入中断或同步异常时只有 `mcycle` 加一。例如执行 `ECALL` 会进入陷阱，这条指令不计入 `minstret`。两个计数器可通过 `mcountinhibit` 分别暂停。详见 [RISC-V 计数器规范](https://docs.riscv.org/reference/isa/v20260120/unpriv/counters.html)和[机器级 CSR](https://docs.riscv.org/reference/isa/priv/machine.html)。
- 全部 hart 进入 `WFI` 时，整机检查是否已有可唤醒的中断，再算出到最近的 CLINT、Sstc 定时器或 RTC 闹钟还有多久。主循环最多等 10 毫秒。串口或网络输入可以提前唤醒，时钟按实际等待时间推进，上限为本次预算。
- 假设解释器每秒执行 5000 万步，客机循环读 `time` 忙等 1 毫秒，就要执行约 100 万步，现实中可能要等 20 毫秒。如果全部 hart 都进入 `WFI` 等这 1 毫秒，宿主机可以直接等待事件。

外设对时序的依赖各有不同。Linux 用 CLINT 定时器安排调度和超时，RTC 以开机时的宿主机时间为起点，随后跟随虚拟时间。磁盘收到队列通知后同步访问文件，UART 把输出缓冲到轮末，这两者都省略了真实设备的传输时延。虚拟网卡在后台通过宿主机 TCP 收发，连接超时使用宿主机时间。随意加快虚拟时钟，可能让客机先判定超时，后台服务还没完成工作。

[U-Boot 的倒计时](https://docs.u-boot.org/en/latest/usage/environment.html#list-of-environment-variables)由设备树设为 0，GRUB 的等待时间由系统盘决定，若已设为 0 会自动进入内核。

只有一个 hart 就绪时，它可以直接从 RAM [取指](../internal/cpu/step.go)。多个 hart 同时执行时，每个 hart 最多保留 16 个 4 KiB 物理页的副本。取指前核对页版本，其他 hart 或 DMA 改写后会重新读取。执行 `SFENCE.VMA`、切换页表或修改 PMP 权限时，当前执行页的映射随 TLB 一同失效。下次取指要重新检查权限。

解释器把 16 位压缩编码预先[展开并译码](../internal/cpu/decode.go)，所有 hart 共用一张表。每个 hart 有 4096 个 32 位译码槽，按 `PC >> 2` 选槽。取指支持 2 字节对齐，命中时核对机器码。常见的 `ADDI` 及展开后等价的压缩指令直接调用同一个 Go 函数。

### 解释器优化进度

| 方向 | 现在的实现 |
| --- | --- |
| RAM 快速访问 | [TLB](../internal/cpu/mmu.go) 有 1024 个槽。每项用两个 64 位数保存地址标签和物理页基址。标签还记录访问类型、权限和是否必须经过总线。 |
| 译码缓存 | 16 位用共享表，32 位按 PC 选槽并检查原始编码。 |
| 预解析操作数 | 部分实现。压缩指令先展开，可融合的栈指令预先保存寄存器号和字节偏移。其他指令仍在执行时提取字段。 |
| 执行循环 | [RunUntil](../internal/cpu/step.go) 在入口检查 PC 对齐和取指页的特权级。遇到定时器到期、步数用完、外设变化、SYSTEM 指令或陷阱就交回控制权。 |
| 连续指令和基本块 | 解释器连续执行并复用取指页。启用 JIT 后，反复执行的基本块可编译为宿主机代码。每个 hart 单独缓存，重用前核对客机机器码。 |
| 指令融合 | [连续保存或恢复寄存器](../internal/cpu/fusion.go)时，多条同类栈指令共用一次地址转换和执行分派。 |
| 浮点运算 | [浮点单元](../internal/softfloat/round.go)用两个 `uint64` 保存中间尾数。两个双精度数相乘最多需要 106 位，融合乘加在加法完成后只舍入一次。浮点和整数加载共用 RAM 访问路径。 |
| JIT | [即时编译器](../internal/cpu/jit_amd64.go)在 Windows 和 Linux 的 amd64 宿主机上可选。暂不支持的指令、剩余步数不足等情况交回解释器。 |

例如 `C.SDSP ra, 0(sp)` 和 `C.SDSP s0, 8(sp)` 连续出现时，若两条指令都在当前代码页、访问同一个已检查权限的栈页，便可以共用一次地址转换。多 hart 并行时，这批读写只锁一次栈页所在的组。PC 前进 4 字节，按两条指令计数。如果定时器在第一条之后到期，CPU 执行完第一条就交回主板。遇到跨页、取指副本失效或会改变栈指针的读取，CPU 会结束这批操作，重新检查下一条指令。

另一项优化是把 [PMP](../internal/cpu/pmp.go) 的区间计算移到写配置寄存器时。之后检查物理地址只遍历启用的区间，仍按原顺序决定权限。写 PMP、切换页表和执行 `SFENCE.VMA` 时仍清空 TLB 和当前取指映射。

**外设分工**　[串口输入](../internal/vm/console.go)和[网络收发](../internal/vm/network.go)可以阻塞在宿主机 I/O 上，各自通过 goroutine 把结果交给整机。Go 负责把 goroutine 调度到宿主机线程上，一个设备无需独占一个线程。磁盘队列直接读写客机 RAM，完成后再通知中断。定时器跟随客机执行进度。将这些操作全部移入后台需要额外同步描述符、内存写入和中断顺序。

当前解释器和 JIT 的测量范围、对比结果与复测方法见[性能对比](性能对比.md)。

## 历史版本的解释器测试

以下数据来自加入 JIT 前的开发版本，供回顾各次优化。一组历史测量中，单 hart 启动到登录提示用了 175.7 秒，6972 次磁盘请求合计约 0.18 秒。四 hart 启动用了 168.8 秒，其中只有一个 hart 就绪的轮次占了约 119.4 秒。

### 纯 Go 解释器实测

以下两版都启用了 Svade 和压缩栈指令融合。在同一台 Windows 主机上使用 i5-14600KF、Go 1.27.1、`GOAMD64=v1` 和 `-pgo=off`。1 hart 固定在宿主逻辑 CPU 2，4 hart 固定在 0、2、4、8，`GOMAXPROCS` 等于 hart 数。下表中 MIPS 表示整台虚拟机每秒完成的百万条客机指令数。

| 测试 | 1 hart 优化前 → 优化后 | 4 hart 优化前 → 优化后 |
| --- | ---: | ---: |
| 启动到登录提示，秒 | 209.44 → 175.72 | 211.20 → 167.74 |
| 并发求和，秒 | 2.718 → 2.171 | 5.862 → 3.950 |
| Ubuntu 启动期间的 MIPS | 144.1 → 171.7 | 130.2 → 174.7 |
| 整数循环 MIPS | 292.10 → 398.95 | 831.30 → 1292.50 |
| 普通访存循环 MIPS | 215.50 → 267.50 | 407.05 → 492.35 |
| 连续栈读写循环 MIPS | 243.20 → 264.30 | 262.15 → 698.60 |

两轮交替顺序，每次还原同一个 Ubuntu 22.04.5 系统盘副本，内存 4 GiB，每核 1 线程，启用 DHCP。宿主机从进程启动计时到串口出现 `login:`。单 hart 登录平均耗时缩短 16.1%，四 hart 缩短 20.6%。登录后每个 hart 分别运行一个 Bash 求和，每次启动测三轮，用时取六轮中位数。四 hart 同时完成四份任务。

启动吞吐单独用带计数的版本各测一次。Linux 会用 `mcountinhibit` 暂停两个计数器，测量时按各 hart 的执行步数扣除陷阱步数，并把等待时间计入总耗时。三种短循环各测六轮，取中位数。调度上限从每个 hart 每轮 16384 步调至 65536 步，减少同步次数。定时器仍可提前结束本轮，主循环接收的串口和网络输入可能多等一段时间。

浮点密集的程序受益更大。用相同的 RV64GC 可执行文件跑六轮 [riscv-tests](https://github.com/riscv-software-src/riscv-tests/tree/d11abcf43810c3f3abcb3e033d4b7de165cd07e7/benchmarks)，单 hart 矩阵乘法吞吐中位数从 1.87 提高到 66.76 MIPS，稀疏矩阵乘向量从 10.52 提高到 164.34 MIPS。浮点结果与异常标志的验证见 [RVA20 测试记录](RVA20.md#测试方法与边界)。

### 缓存和指令融合实测

这组历史数据的基线已经包含[连续执行和普通 RAM 快速访问](#连续执行与内存访问)。在 i5-14600KF 上使用 Windows、Go 1.27.1 和 `-pgo=off`。三个[小循环](../internal/machine/machine_test.go)各跑六次，固定同一个宿主机逻辑 CPU，轮换执行顺序，取吞吐中位数。单位为百万条客机指令每秒，越高越好。

| 逐步加入的优化 | 整数 | 普通读写 | 连续栈读写 |
| --- | ---: | ---: | ---: |
| 本轮基线 | 281.2 | 188.7 | 155.8 |
| 调整 TLB、译码缓存和 PMP | 292.6 | 184.8 | 149.8 |
| 再加入 LD、SD 快速访问 | 289.3 | 213.4 | 184.2 |
| 再启用 C.LDSP、C.SDSP 融合 | 290.1 | 213.5 | 240.8 |

只比较最后两行，栈读写吞吐增加约 31%，普通读写几乎不变。这个循环每八条指令中就有七条连续栈操作，Ubuntu 的实际指令组合会随启动阶段改变。

上面那次带统计的启动走了约 263.32 亿步。其中约 25.03 亿条栈指令合成 5.15 亿组，少做约 19.88 亿次分派，相当于总步数的 7.55%。每次读写仍然实际执行，客机看到的指令条数也不变。

同一批优化也用 Ubuntu 22.04.5 的系统盘副本做了对照。每组冷启动两次，登录耗时取从进程启动到串口出现 `login:` 的平均值。登录后在每个 hart 并行运行上面的 Bash 求和，每次启动跑三轮，取六轮用时的中位数。数据均为宿主机秒数。

| 配置 | 登录耗时 | 并行求和 |
| --- | ---: | ---: |
| 1 hart 基线 | 224.64 | 2.85 |
| 1 hart 调整缓存和 LD、SD | 197.94 | 2.42 |
| 1 hart 再启用栈指令融合 | 186.45 | 2.47 |
| 4 hart 基线 | 243.54 | 6.36 |
| 4 hart 调整缓存、栈指令及 hart 字段顺序 | 208.89 | 5.92 |

这组数据采自加入 Svade 之前。单 hart 融合后登录平均缩短约 5.8%，Bash 求和略慢。多 hart 把每步更新的步数和 PC 放在同一 hart 的相邻位置，避免反复争用宿主机缓存行。固定输入的早期 Linux 启动另测六次，执行 7,258,112,000 步的中位耗时从 40.10 秒降到 38.17 秒，结束时 PC 和寄存器摘要一致。默认 Svade 下的验证见 [RVA20 对照表](RVA20.md)。

### 连续执行与内存访问

[主板](../internal/machine/run.go)按最近的定时器和本轮剩余步数给每个 hart 设置执行上限。[RunUntil](../internal/cpu/step.go) 在这个范围内连续解释指令。每一步仍按原规则更新 PC、计数器和总线进度。遇到 `SYSTEM` 指令、陷阱、外设变化或到达上限时，控制权交回主板。例如一条指令打开了中断，如果此时已有允许响应的中断，CPU 会在下一条普通指令前进入陷阱。

[地址转换缓存](../internal/cpu/mmu.go)同时记录物理页是否完全位于 RAM。整页通过权限检查后，后续同权限、同页内的[读写](../internal/cpu/access.go)可直接访问 RAM。多 hart 仍使用共享内存锁，写入仍会使取指副本和原子操作的保留失效。跨页访问要逐页检查，外设访问始终经过总线。

不启动 Ubuntu 也能测[整数、访存和连续栈读写](../internal/machine/machine_test.go)。在项目根目录运行下面的命令，`MIPS` 表示所有 hart 每秒合计完成的百万条客机指令数。`ns/op` 对应一整轮，每个 hart 执行 65536 步。三个循环的代码和数据都很小，适合在同一台宿主机上比较修改前后的解释器。

```powershell
go test -run '^$' -bench '^BenchmarkRun(Four)?$' -benchmem -count=3 ./internal/machine
```

在 Windows、i5-14600KF 上使用 Go 1.27.1，编译时关闭 PGO。新旧版本在同一配置下固定使用相同的宿主机逻辑 CPU。完整启动使用同一份已安装 Ubuntu 22.04.5 系统盘的新副本，内核为 `6.8.0-149-generic`，内存 4 GiB，每核 1 线程，使用 DHCP。

| 宿主机计时 | `9e01ee4` | 连续执行优化后 | 耗时减少 |
| --- | ---: | ---: | ---: |
| 1 个 hart，启动到登录提示 | 307.2 秒 | 245.7 秒 | 20.0% |
| 4 个 hart，启动到登录提示 | 305.3 秒 | 245.5 秒 | 19.6% |
| 1 个 hart，1 个求和任务 | 4.37 秒 | 3.34 秒 | 23.5% |
| 4 个 hart，4 个并发求和任务 | 7.99 秒 | 7.09 秒 | 11.3% |

每次从创建进程计到串口出现 `login:`，取两次平均值。登录后在每个逻辑 CPU 上各跑一个 [Bash 求和任务](#核心与硬件线程)，以全部完成为准，取六次中位数。百分比按未舍入的时间计算。宿主机负载会影响结果，请在同一行内比较。另用 32 个 hart 验证全部上线、DHCP、并发求和和正常关机。

用官方安装镜像测试 Linux 内核时，单 hart 启用 Sv39 后执行 7,250,001,920 步，各测两次，平均时间从 62.8 秒降至 45.3 秒，减少 27.9%。这段时间内 CPU 没有空闲等待，内核通过 `mcountinhibit` 暂停了部分指令计数，所以使用总线记录的执行步数。这个结果只覆盖内核启动的一段，不能直接推算安装时间。

关闭测试虚拟机后，在同一个宿主机逻辑 CPU 上交替运行上述基准，各测六次取中位数。整数循环从 191.0 提至 238.2 MIPS，读写循环从 123.3 提至 170.8 MIPS。两个循环每轮均为 0 次堆分配。

完整虚拟机使用 `RunUntil`。调试时逐条调用 `CPU.Step()`，每次都要进入、退出执行循环。在单独的整数循环测试里，这种用法的吞吐量从 224.5 降至 188.2 MIPS。

### 整数指令执行优化

[执行循环](../internal/cpu/step.go)直接从已验证的代码页取指，遇到换页、页末或代码改写才单独处理。[整数指令表](../internal/cpu/rv64i.go)把加法、比较、分支等运算直接写在对应指令旁，减少每一步的间接调用。两版都使用 Go 解释器，沿用同一套固件、磁盘引导流程和虚拟时钟频率。

在 Windows、i5-14600KF 上用 Go 1.27.1 和 `-pgo=off` 编译。每次启动都使用同一份已安装的 Ubuntu 22.04.5 系统盘的新副本，内核为 `6.8.0-149-generic`，内存为 4 GiB，每核 1 线程，网卡使用 DHCP。同一配置固定使用相同的宿主机逻辑 CPU，`GOMAXPROCS` 等于 hart 数。第一轮先跑旧版，第二轮先跑新版。

| 宿主机计时 | 旧版 `626049f` | `9e01ee4` | 耗时减少 |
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

## 减少引导等待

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
