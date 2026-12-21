# RVA23 实现与验证

按 [RVA23 Profiles 1.0 第 3.1 节](https://docs.riscv.org/reference/rva23/v1.0/rva23-profiles.html)逐项核对。仓库附有[规范原文](spec/rva23-profile.pdf)、[非特权手册](spec/riscv-unprivileged.pdf)、[特权手册](spec/riscv-privileged.pdf)和[指令速查表](RV64GC指令速查.xlsx)。

本机在 [RVA20](RVA20.md) 的基础上增加了 B、V、H 等扩展。默认使用小端 RV64、Sv39、Svade，向量长度 128 位。解释器与 JIT 共用同一台机器和异常处理，JIT 不能翻译的指令由解释器执行。**已验证所列功能和测试程序，尚未取得 RVA23 认证。** `Zkt` 和 `Zvkt` 的宿主执行时间没有恒时保证，设备树未声明这两项。

## RVA23U64

| 必选项 | 本机行为与验证 |
| --- | --- |
| RV64I、M、A、F、D、C、Zicsr、Zicntr | 见 [RVA20U64](RVA20.md#rva20u64)。支持 U 模式 ECALL、整数、浮点、原子、压缩指令和基本计数器。 |
| Ziccif、Ziccrse、Ziccamoa、Zicclsm、Za64rs | [共享内存](../internal/memory/shared.go)支持对齐取指原子性、非对齐普通读写和 A 扩展。每个 hart 的 LR 保留集是自然对齐的 64 字节。已测跨 hart 干扰和 DMA 写入，未穷举所有交错次序。 |
| B | [Zba、Zbb、Zbs](../internal/cpu/rv64b.go)覆盖地址生成、基础位操作和单比特操作。 |
| Zihpm | [29 个 64 位计数器](../internal/cpu/counter.go)。事件号 0 停止，1 统计模拟周期，2 统计退休指令。 |
| Zic64b、Zicbom、Zicbop、Zicboz | [缓存块指令](../internal/cpu/extensions.go)以 64 字节为单位。内存一致，管理操作检查权限和访问位，ZERO 检查写权限和脏位并清零。预取按提示处理。 |
| Zihintpause、Zihintntl | 支持 PAUSE、非临时局部性提示及其压缩形式。未模拟物理缓存延迟。 |
| Zicond、Zimop、Zcmop、Zcb | 条件置零、MOP 和[新增压缩指令](../internal/cpu/rv64c.go)。ACT 覆盖这些编码和相关组合。 |
| Zfhmin、Zfa | [标量浮点](../internal/cpu/rv64fd.go)支持半精度装载、存储、搬运、转换和附加浮点操作，沿用[软件浮点](../internal/softfloat)的舍入和异常标志。完整 Zfh 半精度算术为可选项。 |
| V、Zvbb、Zvfhmin | [RVV 1.0](../internal/cpu/vector.go)，VLEN=128、ELEN=64。实现掩码、分段和索引访存、整数与浮点运算、向量位操作及最小半精度转换。见[向量回归](../internal/cpu/vector_test.go)。 |
| Zawrs | WRS.NTO、WRS.STO 在保留有效且没有挂起中断时让出本轮执行，允许提前恢复。 |
| Supm | [指针标记](../internal/cpu/extensions.go)支持 PMLEN=0、7、16，按有效权限处理显式数据地址。 |
| Zkt、Zvkt | 客机计时模型中，每条正常完成的指令占一步，融合与 JIT 也按原指令数计步。该模型不能证明物理宿主上的数据无关延迟，不能据此作安全保证。 |

## RVA23S64

包含上述全部用户态要求。下表的 Sha 展开为 H 和全部配套要求。

| 必选项 | 本机行为与验证 |
| --- | --- |
| Zifencei、Ss1p13 | [CSR](../internal/cpu/csr.go)、[中断](../internal/cpu/interrupt.go)、[异常与返回](../internal/cpu/trap.go)按特权架构 1.13 实现相关路径。覆盖 ECALL 委派、WFI、FENCE.I 和代码改写，未逐条形式化验证手册。 |
| Svbare、Sv39、Svade、Ssccptr | [MMU](../internal/cpu/mmu.go)读取物理页表，检查 PMP。默认由系统处理 A/D 缺页。将 `svade` 改为 `false` 会启用自动更新，偏离此配置要求。 |
| Svpbmt、Svnapot、Svinval | 支持 PBMTE 开关、PTE 内存类型与保留编码检查，普通访存按同步顺序执行。支持 64 KiB NAPOT 映射。SINVAL、HINVAL 等采用清空本 hart 地址翻译缓存的保守实现。 |
| Sstvecd、Sstvala | 支持有效四字节对齐的直接入口，包括映射后的地址 0。非法及虚拟指令报告原指令，访存故障报告故障虚拟地址。 |
| Sscounterenw、Sscofpmf | `scounteren` 的计数器开关可写，支持按 M、S、U、VS、VU 过滤、溢出标记、`scountovf` 和中断 13。 |
| Sstc | 支持 `stimecmp`、`vstimecmp`、`htimedelta` 及访问权限。写比较值后重新采样中断。[定时器测试](../internal/machine/machine_test.go)覆盖执行段中途改写。 |
| Ssnpm、Ssu64xl | `senvcfg`、`henvcfg` 支持 0、7、16 位指针标记，用户态 XLEN 固定 64 位。 |
| Sha 中的 H | [HS、VS、VU](../internal/cpu/hypervisor.go)，两阶段翻译、虚拟中断、HLV、HLVX、HSV、HFENCE 与陷阱返回。VMID 为 14 位。GEILEN=0，由 HS 注入客机外部中断。 |
| Ssstateen、Shcounterenw | 实现 `mstateen0…3`、`hstateen0…3` 和 `sstateen0…3`，未提供的可选状态读零。支持写入 `hcounteren` 并限制 VS、VU 对计数器的访问。 |
| Shvstvala、Shtvala、Shvstvecd | [两阶段异常测试](../internal/cpu/hypervisor_test.go)覆盖 VS 直接陷阱、故障地址、G 阶段故障的 `htval=GPA>>2` 和隐式页表访问。 |
| Shvsatpa、Shgatpa | `satp` 与 `vsatp` 支持 Bare、Sv39，`hgatp` 支持 Bare、Sv39x4。未提供可选的 Sv48。 |

## 验证记录

| 验证方式 | 结果 | 范围 |
| --- | ---: | --- |
| ACT 4.1.0，RVA23S64 | 663/663 | 自检 ELF 共 506 个非特权、157 个特权程序。解释器和 JIT 各跑一轮。 |
| ACT 4.1.0，RVA20 | 480/480 | 两种执行方式均通过，具体生成条件见 [RVA20 测试方法](RVA20.md#测试方法与边界)。 |
| [riscv-tests](https://github.com/riscv-software-src/riscv-tests/tree/d11abcf43810c3f3abcb3e033d4b7de165cd07e7) | 246/246 | 两种执行方式均通过。原来失败的 `rv64mi-p-breakpoint` 已通过。 |
| [Sail](https://github.com/riscv/sail-riscv) 补充差分 | 7,454/7,454 | Zfa 与半精度标量样本。 |
| Sail 向量差分 | 49,839/49,901 | 38,614 组均执行，11,225 组均触发异常。其余 62 组为保留编码，见下。 |
| [Spike](https://github.com/riscv-software-src/riscv-isa-sim/tree/54903acfd2d03341609eda9ceb103e01ccc0ec0b) 向量差分 | 44,575/49,901 | 与 Sail 使用相同的指令和输入，另将浮点寄存器初值统一为零。其余 5,326 组分类见下。 |
| 向量独立参考检查 | 1,982,070/1,982,070 | 定点算术、扩宽乘加寄存器重叠、掩码、整寄存器与分段访存、仅首元素故障的向量加载。 |

[V 1.0 的寄存器重叠规则](https://docs.riscv.org/reference/isa/unpriv/v-st-ext)将以下编码保留。8 组 `viota.m` 的源掩码与目的组重叠。另有 25 组整数、29 组浮点扩宽乘加用不同的有效元素宽度读取同一寄存器。模拟器选择触发非法指令异常（cause 2），Sail 0.13.1 接受这些编码。没有将差异算作通过，也没有声明可选的 Ssstrict 扩展。

Spike 对上述 8 组 `viota.m` 与本机判定一致，对 54 组扩宽乘加与 Sail 判定一致。对全部 49,901 组样本，按[非特权手册](spec/riscv-unprivileged.pdf)核对了下列差异。

| 数量 | 与 Spike 有何区别 | 规范依据 |
| ---: | --- | --- |
| 3,641 | `vstart` 非零时本机能从指定元素恢复，Spike 的[算术指令默认不支持中途恢复](https://github.com/riscv-software-src/riscv-isa-sim/blob/54903acfd2d03341609eda9ceb103e01ccc0ec0b/riscv/processor.cc#L64)，触发非法指令异常。 | §31.3.7 允许实现拒绝它自身不会产生的恢复点。 |
| 1,684 | 同一寄存器被当作不同宽度的源读取，本机触发非法指令，Spike 执行。其中 1,555 组同时读取掩码与数据 `v0`，54 组为上述扩宽乘加，其余 75 组涉及不同宽度的源向量、归约初值、索引或压缩掩码。 | §31.5.2 将这类编码保留。 |
| 1 | `vfredusum.vs` 的掩码选中零个元素，初值为 NaN。本机保留原值，Spike 生成规范 NaN。 | §31.14.3.2 允许两种处理。 |

不同测试集有交集。ACT 该版本的上述 ELF 没有覆盖完整 V、H、Zkt 或 Zvkt。JIT 测试允许正常回退到解释器。

- 另取 347 个整数、压缩和向量运算编码，每个编码运行 80 组输入，每组连续执行四次后读取 `time`。解释器和 JIT 各检查 111,040 次运算。`mcycle`、`minstret` 和主板时钟均按原指令数前进。这只验证客机的计时模型，不覆盖宿主延迟。
- 输入相同的 111,800 组随机短程序，解释器和 JIT 对照累计 649,644,624 步。覆盖压缩指令、分支提前退出、跨页、两阶段翻译、断点和代码缓存回卷，未发现相同执行预算下的差异。两种执行引擎共用的语义仍需外部参考验证。
- Debian 13 普通用户程序实测 `vlenb=16`、向量加法与归约、Zvbb、Zvfhmin、Zfa 和 Zfhmin。
- Ubuntu 22.04.5 换用 6.17.0-38-generic 内核并启用 JIT 后，32 核 × 2 线程共 64 个逻辑 CPU 全部上线。父进程对运行中的子进程设置 CPU 亲和性，按 0～63 顺序循环两轮。子进程每轮先写入不同的寄存器内容，在共享内存上等待迁移，再核对全部 `v0…v31`、`vl`、`vtype`、`vcsr`、`ft0` 和 `fflags`，最后用 `getcpu` 确认实际 CPU。128 次检查全部通过。写入到核对之间由父进程发起系统调用，因为 [Linux 6.17 处理系统调用时会丢弃调用线程的向量状态](https://github.com/torvalds/linux/blob/v6.17/arch/riscv/kernel/traps.c#L336)。
- 在 Ubuntu 6.8 的测试内核中加载 KVM 模块，Linux 识别 Sv39x4 和 14 位 VMID。通过 [KVM API](https://docs.kernel.org/virt/kvm/api.html)创建内层虚拟机，执行小段 RV64 代码，收到写入地址 `0x10000000`、宽度 4 字节、值 42 的 MMIO 退出。两种执行方式均成功。
- 进一步用同一 KVM 接口启动第二层 Linux 6.8.0-149-generic。外层为单 hart 和 896 MiB，内层为 1 个 vCPU 和 256 MiB。按 [Linux 引导约定](https://docs.kernel.org/arch/riscv/boot.html)设置 `pc=0x80200000`、`a0=0`、`a1=内层设备树地址`，提供独立的内核和 initramfs。外层通过 KVM 的 MMIO 退出把内层串口访问交给[本项目的 16550 设备](../internal/machine/uart.go)。两种执行方式都在串口收到内层用户态写入的 `KVM_L2_STDOUT hello`，看到 PID 1 读取 `/proc/version`，定时等待后求和得到 524800，正常关机并返回 `KVM_EXIT_SYSTEM_EVENT`。本次只运行最小用户空间，没有在内层安装完整发行版。

## 复测方法

日常用 `go test ./...`。外部测试使用带 `arch` 构建标签的[测试入口](../internal/machine/arch_test.go)，无需系统盘。正式程序仍只从虚拟机目录启动。

1. 在 [riscv-arch-test 4.1.0](https://github.com/riscv/riscv-arch-test/releases/tag/4.1.0) 的仓库根目录按上游说明安装依赖。本次使用 GCC 16.1.0 和 Sail 0.13.1，采用上游自带的 `sail-RVA23S64` 参考配置。

   ```sh
   CONFIG_FILES=config/sail/sail-RVA23S64/test_config.yaml make -j4
   ```

2. 在本项目根目录，将 `ELFS` 替换为上一步输出的绝对路径。每个程序独占一个 hart 和 4 MiB RAM，通过 `tohost=1` 判定成功。也可指定带 `tohost` 符号的 RV64 riscv-tests 目录。

   ```sh
   ELFS=/path/to/riscv-arch-test/work/sail-RVA23S64/elfs
   go test -tags arch -count=1 -v ./internal/machine -run '^TestArchitecture$' -args -elfdir "$ELFS"
   go test -tags arch -count=1 -v ./internal/machine -run '^TestArchitecture$' -args -elfdir "$ELFS" -jit
   ```
