package cpu

const (
	interruptBit = uint64(1) << 63
	ssip         = 1 << 1
	msip         = 1 << 3
	stip         = 1 << 5
	mtip         = 1 << 7
	seip         = 1 << 9
	meip         = 1 << 11
	lcofi        = 1 << 13

	sInterrupts  = ssip | stip | seip | lcofi
	mInterrupts  = msip | mtip | meip
	vsInterrupts = (ssip | stip | seip) << 1
)

// SetSignals 更新 CLINT 和 PLIC 的中断电平，保留固件写入的 S 级挂起位。
func (c *CPU) SetSignals(software, timer, externalM, externalS bool) {
	c.seip = externalS
	v := c.CSR[mip] &^ mInterrupts
	if software {
		v |= msip
	}
	if timer {
		v |= mtip
	}
	if externalM {
		v |= meip
	}
	c.CSR[mip] = v
}

func (c *CPU) pending() uint64 {
	v := c.CSR[mip] | c.CSR[hvip]
	if c.seip {
		v |= seip
	}
	return v
}

// EnabledInterrupts 返回本地已使能的挂起中断。即使全局中断关闭，也能唤醒 WFI。
func (c *CPU) EnabledInterrupts() uint64 {
	return c.pending() & c.CSR[mie]
}

// 先看目标特权级，再按外部、软件、定时器的顺序处理。
// 低特权模式运行时，更高一级的中断不受那一级全局使能位的限制。
func (c *CPU) interrupt(pending uint64) *Exception {
	var ready uint64
	if c.Priv < ModeM || c.CSR[mstatus]&mIE != 0 {
		ready = pending &^ c.CSR[mideleg]
	}
	pending &= c.CSR[mideleg]
	if ready == 0 && (c.Virtual || c.Priv == ModeU || c.Priv == ModeS && c.CSR[mstatus]&sIE != 0) {
		ready = pending &^ c.CSR[hideleg]
	}
	if ready == 0 && c.Virtual && (c.Priv == ModeU || c.CSR[vsstatus]&sIE != 0) {
		ready = pending & c.CSR[hideleg]
	}
	for _, irq := range []struct {
		code uint64
		name string
	}{
		{11, "MEI"}, {3, "MSI"}, {7, "MTI"}, {9, "SEI"}, {1, "SSI"}, {5, "STI"},
		{10, "VSEI"}, {2, "VSSI"}, {6, "VSTI"}, {13, "LCOFI"},
	} {
		if ready&(1<<irq.code) != 0 {
			return &Exception{Code: interruptBit | irq.code, Reason: irq.name}
		}
	}
	return nil
}
