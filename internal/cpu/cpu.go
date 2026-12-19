// Package cpu 实现单个 RV64GC 硬件线程。
package cpu

// Privilege 的数值与 RISC-V 特权模式的二进制编码一致。
type Privilege uint8

const (
	ModeU Privilege = 0b00 // 应用程序
	ModeS Privilege = 0b01 // Linux 内核
	ModeM Privilege = 0b11 // OpenSBI 固件
)

// CPU 表示一个硬件线程（hart）。初版只有一个核心，运行一个 hart。
type CPU struct {
	Name   string // 处理器型号
	HartID uint64 // 硬件线程编号，单核时为 0

	PC   uint64     // 当前指令的地址
	Priv Privilege  // 当前特权模式，复位时应设为 ModeM
	X    [32]uint64 // 整数寄存器 x0～x31，x0 始终读作 0
	F    [32]uint64 // 浮点寄存器 f0～f31，保存单精度和双精度的原始位

	// CSR 地址有 12 位。这里按地址预留槽位，部分地址无效或共享状态。
	CSR         [4096]uint64
	scratch     *step // 单 hart 复用单步临时变量
	tlb         [256]translation
	clock       uint64      // CLINT 提供的 time
	seip        bool        // PLIC 的 S 级外部中断线，与 mip.SEIP 软件位分开
	reservation reservation // LR 建立，SC 消耗
}

// Reset 保留处理器型号和编号，把执行状态恢复到本机的上电初值。
func (c *CPU) Reset(pc uint64) {
	*c = CPU{Name: c.Name, HartID: c.HartID, PC: pc, Priv: ModeM, scratch: &step{}}
	c.CSR[mstatus] = 1 << 13 // 裸机示例默认启用浮点，FS = Initial
}

func (c *CPU) writeX(rd uint32, value uint64) {
	if rd != 0 {
		c.X[rd] = value
	}
}
