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

const (
	sIE   = 1 << 1
	mIE   = 1 << 3
	sPIE  = 1 << 5
	mPIE  = 1 << 7
	spp   = 1 << 8
	vs    = 3 << 9
	mpp   = 3 << 11
	fs    = 3 << 13
	mprv  = 1 << 17
	sum   = 1 << 18
	mxr   = 1 << 19
	tvm   = 1 << 20
	tw    = 1 << 21
	tsr   = 1 << 22
	sMask = sIE | sPIE | spp | vs | fs | sum | mxr
	mMask = sMask | mIE | mPIE | mpp | mprv | tvm | tw | tsr | mgva | mpv
)

var systemOps = []operation{
	{0xb3c0707f, 0x81c04073, func(s *step) error { return s.putX(0) }}, // MOP.R
	{0xb200707f, 0x82004073, func(s *step) error { return s.putX(0) }}, // MOP.RR
	{0x0000707F, 0x00001073, csr},                                      // CSRRW
	{0x0000707F, 0x00002073, csr},                                      // CSRRS
	{0x0000707F, 0x00003073, csr},                                      // CSRRC
	{0x0000707F, 0x00005073, csr},                                      // CSRRWI
	{0x0000707F, 0x00006073, csr},                                      // CSRRSI
	{0x0000707F, 0x00007073, csr},                                      // CSRRCI
	{0x0000707F, 0x0000100F, fence},                                    // FENCE.I
	{0xFFFFFFFF, 0x30200073, mret},                                     // MRET
	{0xFFFFFFFF, 0x10500073, wfi},                                      // WFI
	{0xFE007FFF, 0x12000073, sfenceVMA},                                // SFENCE.VMA
	{0xFFFFFFFF, 0x10200073, sret},                                     // SRET
}

// CSRRW 总是写。置位和清位指令根据源字段编号判断是否写入。
func csr(s *step) error {
	s.retire() // CSR 指令读取的是前一条指令执行完毕后的计数。
	addr := uint32(s.i >> 20)
	op := s.i.funct3() & 3
	write := op == 1 || s.i.rs1() != 0
	addr, err := s.csrAddress(addr, write)
	if err != nil {
		return err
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
		// SEIP 外部电平只参与读取。VSSIP 则是 hvip 中可读写的软件挂起位。
		base := old
		if addr == mip {
			base = s.CSR[mip] | s.CSR[hvip]
		}
		if op == 2 {
			v = base | v
		}
		if op == 3 {
			v = base &^ v
		}
		s.writeCSR(addr, v)
		// 显式写计数器的这一条指令不再给它加一。
		if addr >= mcycle && addr <= hpmBase+31 {
			s.inhibit |= 1 << (addr - mcycle)
		}
	}
	return s.putX(old)
}

func (c *CPU) readCSR(addr uint32) (uint64, bool) {
	if isPMP(addr) {
		return c.CSR[addr], true
	}
	switch addr {
	case vstart, vxsat, vxrm, vcsr, vl, vtype, vlenb:
		return c.readVectorCSR(addr)
	case tselect:
		return c.CSR[tselect], true
	case tdata1:
		return c.triggers[c.CSR[tselect]].control, true
	case tdata2:
		return c.triggers[c.CSR[tselect]].address, true
	case tinfo:
		return 1<<2 | 1<<6, true // 支持 mcontrol 和 mcontrol6
	case stimecmp, vstimecmp:
		return c.CSR[addr], c.Priv == ModeM || c.CSR[menvcfg]&stce != 0 && c.CSR[mcounteren]&2 != 0
	case menvcfg, senvcfg:
		return c.CSR[addr], true
	case henvcfg:
		return c.CSR[addr] & (c.CSR[menvcfg] | ^uint64(stce|pbmte)), true
	case hstatus:
		return c.CSR[addr] | 2<<32, true
	case hgeie, hgeip:
		return 0, true
	case hgatp:
		return c.CSR[addr], c.Priv != ModeS || c.Virtual || c.CSR[mstatus]&tvm == 0
	case hideleg:
		return c.CSR[addr] & c.CSR[mideleg], true
	case vsie:
		return c.vsIRQs(c.CSR[mie]), true
	case vsip:
		return c.vsIRQs(c.pending()), true
	case hie:
		return c.CSR[mie] & vsInterrupts, true
	case hip:
		return c.pending() & vsInterrupts, true
	case fflags, frm, fcsr:
		if !c.floatEnabled() {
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
	case mstatus, sstatus, vsstatus:
		v := c.CSR[mstatus] | 2<<32 | 2<<34 // UXL、SXL 都是 RV64
		if addr == vsstatus {
			v = c.CSR[vsstatus] | 2<<32
		} else if addr == sstatus {
			v &= sMask | 2<<32
		}
		if v&fs == fs || v&vs == vs {
			v |= 1 << 63
		}
		return v, true
	case sie:
		return c.CSR[mie] & c.CSR[mideleg] & sInterrupts, true
	case sip:
		return c.pending() & c.CSR[mideleg] & sInterrupts, true
	case mip:
		return c.pending(), true
	case misa:
		// MXL=2，A B C D F H I M S U V
		return 2<<62 | 0x3411af, true
	case mhartid:
		return c.HartID, true
	case mvendorid, marchid, mimpid, 0xf15: // mconfigptr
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
			now := c.scratch.bus.Time()
			if c.Virtual {
				now += c.CSR[htimedelta]
			}
			return now, true
		}
		return c.CSR[mcycle], true
	case vstvec, vsscratch, vsepc, vscause, vstval, vsatp, hedeleg, hcounteren,
		htval, htinst, hvip, htimedelta, mtinst, mtval2,
		stvec, scounteren, sscratch, sepc, scause, stval,
		medeleg, mideleg, mie, mtvec, mcounteren, mcountinhibit, mscratch, mepc, mcause, mtval, mcycle, minstret:
		return c.CSR[addr], true
	}
	if addr&^3 == mstateen || addr&^3 == hstateen || addr&^3 == sstateen {
		return c.readStateEn(addr), true
	}
	return c.readHPM(addr)
}

func (c *CPU) writeCSR(addr uint32, v uint64) {
	if isPMP(addr) {
		c.writePMP(addr, v)
		c.flushTLB()
		return
	}
	switch addr {
	case vstart, vxsat, vxrm, vcsr:
		c.writeVectorCSR(addr, v)
		return
	case tselect:
		if v >= uint64(len(c.triggers)) {
			return
		}
	case tdata1:
		c.configureTrigger(v)
		return
	case tdata2:
		c.triggers[c.CSR[tselect]].address = v
		return
	case tinfo:
		return
	case misa, hgeie, hgeip:
		return
	case hstatus:
		v &= hupmm | tsr | tw | tvm | hu | spvp | spv | hgva
		if v&hupmm == 1<<48 {
			v &^= hupmm
		}
		c.CSR[addr] = v
		c.updateMasking()
		return
	case menvcfg, senvcfg, henvcfg:
		c.timerChanged = true
		c.setEnv(addr, v)
		return
	case stimecmp, vstimecmp, htimedelta:
		c.timerChanged = true
	case satp, vsatp, hgatp:
		if addr == hgatp {
			// Sv39x4 根表占 16 KiB。VMID 实现全部 14 位。
			v &^= 3<<58 | 3
		}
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
		c.dirtyFloat()
		return
	case vsstatus:
		v &= sMask
	case sstatus:
		c.CSR[mstatus] = c.CSR[mstatus]&^sMask | v&sMask
		return
	case mstatus:
		v &= mMask
		if v&mpp == 2<<11 {
			v &^= mpp
		}
	case hvip:
		v &= vsInterrupts
	case hip, vsip:
		if addr == vsip {
			v = v << 1 & c.CSR[hideleg]
			if c.CSR[hideleg]&(ssip<<1) == 0 {
				return
			}
		}
		c.CSR[hvip] = c.CSR[hvip]&^(ssip<<1) | v&(ssip<<1)
		return
	case sie, hie, vsie:
		mask := c.CSR[mideleg] & sInterrupts
		if addr == hie {
			mask = vsInterrupts
		}
		if addr == vsie {
			mask = c.CSR[mideleg] & c.CSR[hideleg]
			v = (v << 1 & vsInterrupts) | v&lcofi
		}
		c.CSR[mie] = c.CSR[mie]&^mask | v&mask
		return
	case sip, mip:
		mask := uint64(sInterrupts)
		if addr == mip {
			c.CSR[hvip] = c.CSR[hvip]&^(ssip<<1) | v&(ssip<<1)
		}
		if addr == sip {
			mask = (ssip | lcofi) & c.CSR[mideleg]
		}
		if c.CSR[menvcfg]&stce != 0 {
			mask &^= stip
		}
		c.CSR[mip] = c.CSR[mip]&^mask | v&mask
		return
	case mepc, sepc, vsepc:
		v &^= 1
	case mtvec, stvec, vstvec:
		if v&3 > 1 {
			v &^= 3
		}
	case medeleg:
		v &= 0xf0b7ff
	case hedeleg:
		v &= 0xb1ff
	case mideleg:
		v = v&sInterrupts | vsInterrupts
	case hideleg:
		v &= vsInterrupts | lcofi
	case mie:
		v &= sInterrupts | mInterrupts | vsInterrupts
	case scounteren, mcounteren, hcounteren:
		v &= 0xffffffff
	case mcountinhibit:
		v &= 0xfffffffd
	default:
		switch addr &^ 3 {
		case mstateen, hstateen:
			mask := enableState
			if addr&3 == 0 {
				mask |= enableEnv
			}
			v &= mask
		case sstateen:
			return
		}
		if c.writeHPM(addr, v) {
			return
		}
	}
	c.CSR[addr] = v
}
