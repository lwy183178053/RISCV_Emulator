// Package cpu 实现单个 RV64GC 硬件线程。
package cpu

import "github.com/lwy183178053/RISCV_Emulator/internal/memory"

// Privilege 的数值与 RISC-V 特权模式的二进制编码一致。
type Privilege uint8

const (
	ModeU Privilege = 0b00 // 应用程序
	ModeS Privilege = 0b01 // U-Boot、Linux 内核
	ModeM Privilege = 0b11 // OpenSBI 固件
)

// CPU 保存一个硬件线程（hart）的状态。
type CPU struct {
	HartID uint64 // 硬件线程编号，从 0 开始

	PC   uint64     // 当前指令的地址
	Priv Privilege  // 当前特权模式，复位时应设为 ModeM
	X    [32]uint64 // 整数寄存器 x0～x31，x0 始终读作 0
	F    [32]uint64 // 浮点寄存器 f0～f31，保存单精度和双精度的原始位

	pmp         [pmpCount]pmpRange
	pmpN        int  // 按原顺序保留的有效保护区间数
	scratch     step // 本 hart 复用的单步临时变量
	tlb         [1024]translation
	code        codePage
	decoded     [4096]decoded
	HardwareAD  bool        // 默认 Svade，由系统处理页表 A/D 位缺失
	seip        bool        // PLIC 的 S 级外部中断线，与 mip.SEIP 软件位分开
	reservation reservation // LR 建立，SC 消耗
	codeCache   memory.CodeCache

	// 12 位 CSR 地址预留 4096 个槽位，部分地址无效或共享状态。
	// 大数组放在末尾，让每步都用到的字段靠近一些。
	CSR [4096]uint64
}

// Reset 保留 hart 编号，上电时一次性接好总线，以后每条指令都使用它。
func (c *CPU) Reset(pc uint64, bus Bus) {
	*c = CPU{HartID: c.HartID, PC: pc, Priv: ModeM}
	c.scratch = step{CPU: c, bus: bus, ram: bus.Memory()}
	c.CSR[mstatus] = 1 << 13 // FS = Initial，允许执行浮点指令
}
