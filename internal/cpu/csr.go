package cpu

// 这里只列出当前机器实现的 CSR。别名通过读写函数映射到同一份状态。
const (
	fflags        = 0x001
	frm           = 0x002
	fcsr          = 0x003
	sstatus       = 0x100
	sie           = 0x104
	stvec         = 0x105
	scounteren    = 0x106
	sscratch      = 0x140
	sepc          = 0x141
	scause        = 0x142
	stval         = 0x143
	sip           = 0x144
	satp          = 0x180
	mstatus       = 0x300
	misa          = 0x301
	medeleg       = 0x302
	mideleg       = 0x303
	mie           = 0x304
	mtvec         = 0x305
	mcounteren    = 0x306
	menvcfg       = 0x30a
	mcountinhibit = 0x320
	mscratch      = 0x340
	mepc          = 0x341
	mcause        = 0x342
	mtval         = 0x343
	mip           = 0x344
	mcycle        = 0xb00
	minstret      = 0xb02
	cycle         = 0xc00
	timeCSR       = 0xc01
	instret       = 0xc02
	mvendorid     = 0xf11
	marchid       = 0xf12
	mimpid        = 0xf13
	mhartid       = 0xf14
)

const inhibitCounters = 1 | 4 // mcountinhibit 的 CY 和 IR 位

const (
	sIE   = 1 << 1
	mIE   = 1 << 3
	sPIE  = 1 << 5
	mPIE  = 1 << 7
	spp   = 1 << 8
	mpp   = 3 << 11
	fs    = 3 << 13
	mprv  = 1 << 17
	sum   = 1 << 18
	mxr   = 1 << 19
	tvm   = 1 << 20
	tw    = 1 << 21
	tsr   = 1 << 22
	sMask = sIE | sPIE | spp | fs | sum | mxr
	mMask = sMask | mIE | mPIE | mpp | mprv | tvm | tw | tsr
)

var systemOps = []operation{
	{0x0000707F, 0x00001073, csr},       // CSRRW
	{0x0000707F, 0x00002073, csr},       // CSRRS
	{0x0000707F, 0x00003073, csr},       // CSRRC
	{0x0000707F, 0x00005073, csr},       // CSRRWI
	{0x0000707F, 0x00006073, csr},       // CSRRSI
	{0x0000707F, 0x00007073, csr},       // CSRRCI
	{0x0000707F, 0x0000100F, fence},     // FENCE.I
	{0xFFFFFFFF, 0x30200073, mret},      // MRET
	{0xFFFFFFFF, 0x10500073, wfi},       // WFI
	{0xFE007FFF, 0x12000073, sfenceVMA}, // SFENCE.VMA
	{0xFFFFFFFF, 0x10200073, sret},      // SRET
}

// CSRRW 总是写。置位和清位指令根据源字段编号判断是否写入。
func csr(s *step) error {
	addr := uint32(s.i >> 20)
	op := s.i.funct3() & 3
	write := op == 1 || s.i.rs1() != 0
	if uint32(s.Priv) < (addr>>8&3) || write && addr>>10 == 3 {
		return s.illegal()
	}
	old, ok := s.readCSR(addr)
	if !ok {
		return s.illegal()
	}
	if write {
		v := s.src1()
		if s.i.funct3()&4 != 0 {
			v = uint64(s.i.rs1())
		}
		// SEIP 的硬件电平只参与读取，不能被置位/清位操作写回。
		base := old
		if addr == mip {
			base = s.CSR[mip]
		}
		if op == 2 {
			v = base | v
		}
		if op == 3 {
			v = base &^ v
		}
		s.writeCSR(addr, v)
		// 显式写计数器的这一条指令不再给它加一。
		switch addr {
		case mcycle:
			s.inhibit |= 1
		case minstret:
			s.inhibit |= 4
		}
	}
	return s.putX(old)
}

func (c *CPU) readCSR(addr uint32) (uint64, bool) {
	if isPMP(addr) {
		return c.CSR[addr], true
	}
	switch addr {
	case fflags, frm, fcsr:
		if c.CSR[mstatus]&fs == 0 {
			return 0, false
		}
		v := c.CSR[fcsr]
		if addr == fflags {
			return v & 31, true
		}
		if addr == frm {
			return v >> 5 & 7, true
		}
		return v, true
	case mstatus, sstatus:
		v := c.CSR[mstatus] | 2<<32 | 2<<34 // UXL、SXL 都是 RV64
		if addr == sstatus {
			v &= sMask | 2<<32
		}
		if v&fs == fs {
			v |= 1 << 63
		}
		return v, true
	case sie:
		return c.CSR[mie] & c.CSR[mideleg], true
	case sip:
		return c.pending() & c.CSR[mideleg], true
	case mip:
		return c.pending(), true
	case misa:
		// MXL=2，A C D F I M S U
		return 2<<62 | 0x14112d, true
	case mhartid:
		return c.HartID, true
	case mvendorid, marchid, mimpid, menvcfg:
		return 0, true
	case satp:
		return c.CSR[satp], c.Priv != ModeS || c.CSR[mstatus]&tvm == 0
	case cycle, timeCSR, instret:
		mask := uint64(1) << (addr - cycle)
		if c.Priv != ModeM && c.CSR[mcounteren]&mask == 0 || c.Priv == ModeU && c.CSR[scounteren]&mask == 0 {
			return 0, false
		}
		if addr == instret {
			return c.CSR[minstret], true
		}
		if addr == timeCSR {
			return c.scratch.bus.Time(), true
		}
		return c.CSR[mcycle], true
	case stvec, scounteren, sscratch, sepc, scause, stval,
		medeleg, mideleg, mie, mtvec, mcounteren, mcountinhibit, mscratch, mepc, mcause, mtval, mcycle, minstret:
		return c.CSR[addr], true
	}
	return 0, false
}

func (c *CPU) writeCSR(addr uint32, v uint64) {
	if isPMP(addr) {
		c.writePMP(addr, v)
		c.flushTLB()
		return
	}
	switch addr {
	case misa, menvcfg: // 固定配置，固件不能通过 ADUE 切换 A/D 策略。
		return
	case satp:
		// 不支持的 MODE 忽略整次写入。切换地址空间时简单地清空 TLB。
		if v>>60 != 0 && v>>60 != 8 {
			return
		}
		c.flushTLB()
	case fflags, frm, fcsr:
		if addr == fflags {
			v = c.CSR[fcsr]&0xe0 | v&31
		}
		if addr == frm {
			v = c.CSR[fcsr]&31 | (v&7)<<5
		}
		c.CSR[fcsr] = v & 255
		c.CSR[mstatus] |= fs
		return
	case sstatus:
		c.CSR[mstatus] = c.CSR[mstatus]&^sMask | v&sMask
		return
	case mstatus:
		v &= mMask
		if v&mpp == 2<<11 {
			v &^= mpp
		}
	case sie:
		mask := c.CSR[mideleg]
		c.CSR[mie] = c.CSR[mie]&^mask | v&mask
		return
	case sip, mip:
		mask := uint64(sInterrupts)
		if addr == sip {
			mask = ssip & c.CSR[mideleg]
		}
		c.CSR[mip] = c.CSR[mip]&^mask | v&mask
		return
	case mepc, sepc:
		v &^= 1
	case mtvec, stvec:
		if v&3 > 1 {
			v &^= 3
		}
	case medeleg:
		v &= 0xb3ff
	case mideleg:
		v &= sInterrupts
	case mie:
		v &= sInterrupts | mInterrupts
	case scounteren, mcounteren:
		v &= 7
	case mcountinhibit:
		v &= inhibitCounters
	}
	c.CSR[addr] = v
}
