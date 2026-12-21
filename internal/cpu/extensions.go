package cpu

const (
	senvcfg    = 0x10a
	stimecmp   = 0x14d
	scountovf  = 0xda0
	henvcfg    = 0x60a
	hstatus    = 0x600
	vsstatus   = 0x200
	vsatp      = 0x280
	hgatp      = 0x680
	hcounteren = 0x606
	vstimecmp  = 0x24d
	htimedelta = 0x605
	cbie       = 3 << 4
	cbcfe      = 1 << 6
	cbze       = 1 << 7
	pmm        = 3 << 32
	pbmte      = 1 << 62
	stce       = 1 << 63
	mpv        = 1 << 39
)

var extraOps = []operation{
	{0xfff07fff, 0x0000200f, cacheBlock},       // CBO.INVAL
	{0xfff07fff, 0x0010200f, cacheBlock},       // CBO.CLEAN
	{0xfff07fff, 0x0020200f, cacheBlock},       // CBO.FLUSH
	{0xfff07fff, 0x0040200f, cacheBlock},       // CBO.ZERO
	{0xfe007fff, 0x16000073, sfenceVMA},        // SINVAL.VMA
	{0xffffffff, 0x18000073, syncInvalidation}, // SFENCE.W.INVAL
	{0xffffffff, 0x18100073, syncInvalidation}, // SFENCE.INVAL.IR
	{0xffffffff, 0x00d00073, waitReservation},  // WRS.NTO
	{0xffffffff, 0x01d00073, waitReservation},  // WRS.STO
}

func syncInvalidation(s *step) error {
	if s.Virtual && s.Priv == ModeU {
		return s.virtualInstruction()
	}
	if s.Priv == ModeU {
		return s.illegal()
	}
	// SINVAL.VMA 已经同步清空本 hart 的翻译缓存。
	return nil
}

func waitReservation(s *step) error {
	// 暂停到本轮结束，随后允许提前恢复。LR 保留和中断状态均不变。
	if s.reservation.size != 0 && s.pending() == 0 && s.ram.Reserved(s.HartID, s.reservation.addr) {
		s.yield = true
	}
	return nil
}

// 合法的 PMM 值支持 0、7、16 位标记。保留值回读为关闭。
func (c *CPU) setEnv(addr uint32, v uint64) {
	mask := uint64(1 | cbie | cbcfe | cbze | pmm)
	if addr != senvcfg {
		mask |= pbmte | stce
	}
	if v&cbie == 2<<4 {
		v &^= cbie
	}
	if v&pmm == 1<<32 {
		v &^= pmm
	}
	if addr == menvcfg && (v|c.CSR[addr])&stce != 0 {
		c.CSR[mip] &^= stip
	}
	c.CSR[addr] = v & mask
	c.updateMasking()
	c.flushTLB()
}

func (c *CPU) updateMasking() {
	c.masking = (c.CSR[menvcfg]|c.CSR[senvcfg]|c.CSR[henvcfg]|c.CSR[hstatus]>>16)&pmm != 0
}

// 指针标记仅用于显式数据访问。分页时符号扩展，物理地址零扩展。
func (c *CPU) dataAddress(addr uint64) uint64 {
	if !c.masking {
		return addr
	}
	mode := c.effective(readPerm)
	if mode == ModeM || c.CSR[mstatus]&mxr != 0 {
		return addr
	}
	cfg, root := uint32(menvcfg), uint32(satp)
	if c.guestAccess(readPerm) {
		if c.CSR[vsstatus]&mxr != 0 || c.hlvx {
			return addr
		}
		cfg, root = henvcfg, vsatp
	}
	if mode == ModeU {
		cfg = senvcfg
	}
	bits := c.CSR[cfg] & pmm
	if c.hlv && c.Priv == ModeU && mode == ModeU {
		bits = (c.CSR[hstatus] >> 16) & pmm
	}
	if bits == 0 {
		return addr
	}
	width := 57
	if bits == pmm {
		width = 48
	}
	if c.CSR[root]>>60 != 0 {
		return sext(addr, width)
	}
	return addr & (1<<width - 1)
}

func cacheBlock(s *step) error {
	op := s.i >> 20
	gate := uint64(cbcfe)
	if op == 0 {
		gate = cbie
	}
	if op == 4 {
		gate = cbze
	}
	if s.Priv != ModeM && s.CSR[menvcfg]&gate == 0 || !s.Virtual && s.Priv == ModeU && s.CSR[senvcfg]&gate == 0 {
		return s.illegal()
	}
	if s.Virtual && (s.CSR[henvcfg]&gate == 0 || s.Priv == ModeU && s.CSR[senvcfg]&gate == 0) {
		return s.virtualInstruction()
	}
	// 缓存一致，普通管理指令只需检查权限和 A 位。ZERO 还需要写权限和 D 位。
	addr := s.dataAddress(s.src1())
	perm := byte(readPerm)
	if op == 4 {
		perm = writePerm
	}
	pa, err := s.resolve(addr&^63, 64, perm)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			if e.Code == 5 || e.Code == 13 || e.Code == 21 {
				e.Code += 2
			}
			// 直接访问出错时报告 rs1 在块内的位置。隐式查表出错仍报告页表项地址。
			if e.Code == 23 && e.inst == 0 {
				e.gpa |= addr >> 2 & 15
			}
			e.Value = addr
		}
		return err
	}
	if !s.ram.ContainsPage(pa &^ pageMask) {
		return fault(7, addr, "缓存块不在 RAM")
	}
	if op == 4 {
		for off := uint64(0); off < 64; off += 8 {
			s.ram.WriteMapped64(pa+off, 0)
		}
	}
	return nil
}
