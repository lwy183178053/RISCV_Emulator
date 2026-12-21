# RVA20 实现与验证

按 [RISC-V Profiles 1.0 第 5 章](https://docs.riscv.org/reference/rva20-rvi20-rva22/v1.0/rva20.html)核对。下载的[规范原文](spec/riscv-profiles-v1.0.pdf)在 PDF 第 14～18 页，S 模式以[特权架构 1.11](spec/riscv-privileged-v1.11.pdf)为准。RVA20 定义 U、S 两个配置，没有单独的 M 模式配置。

本机默认配置已实现下列必选项，通过本次所选的 480 个架构测试程序。每行列出实际覆盖的行为。测试有边界，尤其是多 hart 的所有执行次序和受限 LR/SC 循环的前进保证，有限次运行无法给出穷尽证明。项目未取得 RISC-V 官方认证。

## RVA20U64

| 要求 | 实现与验证 |
| --- | --- |
| RV64I，小端 | [整数指令](../internal/cpu/rv64i.go)、[小端 RAM](../internal/memory/ram.go)。ACT 的 I 组 51 个程序通过。 |
| ECALL | 应用发起系统调用。[陷阱测试](../internal/cpu/privileged_test.go)检查 U → S 和 SRET 返回，Ubuntu 运行真实用户程序。 |
| FENCE.TSO | 按更强的普通 FENCE 处理。访存同步完成，无延迟提交的写缓冲。[测试](../internal/cpu/privileged_test.go)执行编码 `0x8330000F`。 |
| M | [乘除法](../internal/cpu/rv64m.go)覆盖高半乘积、除零和符号溢出。ACT 的 M、Zmmul 组通过。 |
| A | [LR/SC 与 AMO](../internal/cpu/rv64a.go)支持 W、D 和 aq、rl 排序位。ACT 的 Zalrsc、Zaamo 组通过。 |
| F、D | [单、双精度](../internal/cpu/rv64fd.go)支持 5 种舍入模式、NaN 装箱和异常标志。ACT 的 F 组 82 个、D 组 114 个通过。 |
| C | [压缩指令](../internal/cpu/rv64c.go)展开后复用原指令逻辑，陷阱保留原始编码。ACT 的 Zca、Zcd 组通过。 |
| Zicsr | [CSR](../internal/cpu/csr.go)检查访问特权、只读属性、置位与清位。ACT 6 个程序通过。 |
| Zicntr | `cycle`、`time`、`instret` 及两级访问控制。[计数测试](../internal/cpu/step_test.go)覆盖计数暂停、写回和禁止访问。 |
| Ziccif | [取指](../internal/cpu/step.go)保证自然对齐的 16、32 位读取完整。并行时读带版本的整页副本，局部 PMP 权限下也一次读取对齐指令。见 [TestAtomicInstructionFetch](../internal/cpu/step_test.go)。 |
| Ziccrse | [同页干扰测试](../internal/machine/machine_test.go)在 1、2 hart 下各做 100 次 LR、相距 256 字节写入、SC，每次成功。竞争同一地址时只有一个 hart 写回成功。 |
| Ziccamoa | 主内存支持交换、加、位运算和有符号、无符号极值操作。[四 hart 并发加法](../internal/machine/machine_test.go)验证不丢更新。 |
| Za128rs | [保留区域](../internal/memory/shared.go)为自然对齐、连续的 64 字节。普通写、AMO、页表回写、[磁盘](../internal/virtio/virtio_test.go)和[网卡](../internal/virtio/virtio_test.go)只清除重叠区域。 |
| Zicclsm | [普通访存](../internal/cpu/access.go)支持未对齐和跨页。ACT 的 Misalign、MisalignF、MisalignD、MisalignZca 共 20 个程序通过。 |

普通 RAM 允许未对齐访问。根据特权架构 1.11 第 3.5.3 节，本机对未对齐的 LR 报加载访问错误 5，对 SC、AMO 报存储访问错误 7，避免将原子操作拆成几次普通访存。设备寄存器仍遵守各设备的地址和宽度规则。

## RVA20S64

| 要求 | 实现与验证 |
| --- | --- |
| RV64I 和全部 U64 必选扩展 | S 模式共用上述执行路径。启用委托时，U 模式 ECALL 进入 S 模式，S 模式通过 ECALL 请求 OpenSBI 服务。 |
| Zifencei | [FENCE.I](../internal/cpu/csr.go)执行时前面的写入已完成。后续取指检查代码是否改变，ACT 的 Zifencei 组和跨 hart 改写测试通过。 |
| Ss1p11 | 按 1.11 核对 [S 级 CSR](../internal/cpu/csr.go)、[中断](../internal/cpu/interrupt.go)、[陷阱与返回](../internal/cpu/trap.go)、WFI、SFENCE.VMA 和地址转换。另跑了 `rv64si` 的 7 个程序。 |
| Svbare | `satp.MODE=0` 直接使用物理地址，仍执行 PMP 权限检查。ACT 的 Svbare 组通过。 |
| Sv39 | [三级页表](../internal/cpu/mmu.go)检查地址符号扩展、用户权限、SUM、MXR、大页对齐、跨页故障和切换映射。支持 4 KiB、2 MiB、1 GiB 页。 |
| Svade | 缺 A 时取指、读、写分别报 12、13、15，写入缺 D 时也报 15。页表项保持原值。ACT 的 S、U 两个程序和 [TestSvade](../internal/cpu/privileged_test.go)通过。 |
| Ssccptr | 模拟 MMU 从主内存读取 8 字节页表项，检查 [PMP](../internal/cpu/pmp.go)。ACT 的 SvPMP 组覆盖页表读取权限。 |
| Sstvecd | `stvec` 可直接指向任意有效的四字节对齐虚拟地址。[零地址测试](../internal/cpu/privileged_test.go)实际执行了映射在零地址的处理程序。 |
| Sstvala | [异常值测试](../internal/cpu/privileged_test.go)检查故障虚拟地址、跨页取指后半字、16 位非法指令及最长 32 位的原始指令位。支持 EBREAK、C.EBREAK 和[地址断点](../internal/cpu/trigger.go)。 |

在 [config.json](Ubuntu启动.md#虚拟机目录与配置) 中省略 `svade` 或设置为 `true` 即使用上述行为。显式设为 `false` 时，全部 hart 改用硬件自动更新 A/D，设备树不再声明 Svade。此配置不满足 RVA20S64 的 Svade 要求。

## 可选项和建议

| 项目 | 结果 |
| --- | --- |
| Ssu64xl | 支持，`sstatus.UXL` 固定为 2，用户态使用 64 位。 |
| Zihpm | 有 29 个[可编程计数器](../internal/cpu/counter.go)，可按特权级过滤周期或退休指令事件。 |
| Sv48 | 未实现。写入不支持的 `satp.MODE` 保持原值。 |
| 未实现的操作码 | 按规范建议触发非法指令异常。标准定义的提示指令按其语义处理。 |

## 测试方法与边界

1. [RISC-V 架构测试 4.1.0](https://github.com/riscv/riscv-arch-test/releases/tag/4.1.0) 使用 GCC 16.1.0 和 [Sail 0.13.1](https://github.com/riscv/sail-riscv) 生成自检程序。单 hart、2 GiB RAM、16 个 PMP 条目，每个 ELF 用独立的机器状态运行，同时检查串口通过标记和 `tohost=1`。非特权目录 352/352，特权目录 128/128。数字表示程序数。
2. 其中 478 个使用特权架构 1.11 的测试配置。工具的 UDB 0.1.16 要求命名的 Svade 扩展搭配较新特权版本，因此另外 2 个 Svade 程序单独用 1.12 的参考配置生成。两批都使用同一个模拟器，未修改测试汇编或预期结果。
3. [riscv-tests](https://github.com/riscv-software-src/riscv-tests/tree/d11abcf43810c3f3abcb3e033d4b7de165cd07e7) 另测了 U 级 222/222、S 级 7/7 和 M 级 17/17。原来失败的 `rv64mi-p-breakpoint` 会读写 `tselect`、`tdata1`、`tdata2`。加入两个精确地址触发器后，执行、读取、写入和原子操作断点均通过。未实现外部调试器、JTAG 或 Debug Mode。
4. 用 [Berkeley SoftFloat 的 RISC-V 参考实现](https://github.com/ucb-bar/berkeley-softfloat-3/tree/c7108fe3ed4138751b141840b1cc359af0f1d445)对照 2700 万组常规样本和 1800 万组边界样本，结果位和异常标志均匹配。覆盖两种精度、五种舍入模式、加减乘除、融合乘加、平方根、格式转换和比较。边界样本包括乘加相消、舍入中点、上下溢和整数转换极值。
5. 在四 hart Ubuntu 22.04.5 上用 [Linux 的 riscv_flush_icache 系统调用](https://github.com/torvalds/linux/blob/v6.8/arch/riscv/kernel/sys_riscv.c)同步两次代码改写，确认两次执行得到不同的新值。再由两个进程共享一页内存，分别用 LR/SC 累加和相隔 256 字节的普通写入，两个计数均达到 65,536。

项目内的 Go 回归可直接运行。竞态检测在 Linux 或 WSL 中运行，需要启用 cgo。集成测试请先[准备启动材料](Ubuntu启动.md#准备启动材料)。

```sh
go test -count=1 ./...
go test -race -shuffle=on -cpu=1,2,4,8 ./...
go test -tags integration -timeout=10m ./internal/vm
```

日常测试无需安装系统。用项目内的 [ELF 测试入口](../internal/machine/arch_test.go)也已分别在解释器和 JIT 下复测 ACT 480/480、riscv-tests 246/246。可用[架构回归命令](RVA23.md#复测方法)指定自己的测试目录。测试镜像、生成工具和工作缓存不进入模拟器启动流程。
