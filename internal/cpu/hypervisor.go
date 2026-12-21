package cpu

// H 扩展在 S/U 权限之外增加 V 位。V=0 的 S 模式称为 HS，V=1 时为 VS 或 VU。
const (
	sstateen  = 0x10c
	vsie      = 0x204
	vstvec    = 0x205
	vsscratch = 0x240
	vsepc     = 0x241
	vscause   = 0x242
	vstval    = 0x243
	vsip      = 0x244
	mstateen  = 0x30c
	mtinst    = 0x34a
	mtval2    = 0x34b
	hedeleg   = 0x602
	hideleg   = 0x603
	hie       = 0x604
	hgeie     = 0x607
	hstateen  = 0x60c
	htval     = 0x643
	hip       = 0x644
	hvip      = 0x645
	htinst    = 0x64a
	hgeip     = 0xe12

	hgva        = 1 << 6
	spv         = 1 << 7
	spvp        = 1 << 8
	hu          = 1 << 9
	mgva        = 1 << 38
	hupmm       = 3 << 48
	enableState = uint64(1) << 63
	enableEnv   = uint64(1) << 62
)

var hypervisorOps = []operation{
	{0xfe007fff, 0x22000073, hfence},      // HFENCE.VVMA
	{0xfe007fff, 0x62000073, hfence},      // HFENCE.GVMA
	{0xfe007fff, 0x26000073, hfence},      // HINVAL.VVMA
	{0xfe007fff, 0x66000073, hfence},      // HINVAL.GVMA
	{0xf200707f, 0x60004073, guestMemory}, // HLV、HLVX
	{0xf2007fff, 0x62004073, guestMemory}, // HSV
}

func hfence(s *step) error {
	if s.Virtual {
		return s.virtualInstruction()
	}
	if s.Priv == ModeU || s.Priv == ModeS && s.i&(1<<30) != 0 && s.CSR[mstatus]&tvm != 0 {
		return s.illegal()
	}
	s.flushTLB()
	return nil
}

func guestMemory(s *step) error {
	store := s.i>>25&1 != 0
	size := 1 << (s.i >> 26 & 3)
	op := s.i.rs2()
	if !store && !(op == 0 || op == 1 && size < 8 || op == 3 && (size == 2 || size == 4)) {
		return s.illegal()
	}
	if s.Virtual {
		return s.virtualInstruction()
	}
	if s.Priv == ModeU && s.CSR[hstatus]&hu == 0 {
		return s.illegal()
	}
	// 指令本身在宿主执行，只有本次访存按 SPVP 指定的客机权限走两阶段翻译。
	s.hlv, s.hlvx = true, !store && op == 3
	var err error
	if store {
		err = s.store(s.src1(), size, s.src2())
	} else {
		var value uint64
		value, err = s.read(s.src1(), size, readPerm)
		if err == nil {
			if op == 0 {
				value = sext(value, size*8)
			}
			s.putX(value)
		}
	}
	s.hlv, s.hlvx = false, false
	if ex, ok := err.(*Exception); ok {
		ex.gva = true
	}
	return err
}

// 访存标签区分宿主和客机，当前取指页则在切换 V 时丢弃。
func (c *CPU) setVirtual(v bool) {
	if c.Virtual != v {
		c.Virtual = v
		c.code = codePage{}
	}
}

// V=1 时部分 S 级 CSR 映射到 VS 寄存器组。不存在的寄存器仍报告非法指令。
func (s *step) csrAddress(addr uint32, write bool) (uint32, error) {
	level := addr >> 8 & 3
	if write && addr>>10 == 3 || level == 3 && s.Priv != ModeM {
		return 0, s.illegal()
	}
	if s.Priv == ModeM {
		return addr, nil
	}
	// 先检查 M 是否允许 HS 访问这项状态。HS 也无权访问时，客机应得非法指令。
	if addr == senvcfg || addr == henvcfg {
		if s.CSR[mstateen]&enableEnv == 0 {
			return 0, s.illegal()
		}
		if s.Virtual && s.CSR[hstateen]&enableEnv == 0 {
			return 0, s.virtualInstruction()
		}
	}
	if addr&^3 == sstateen || addr&^3 == hstateen {
		if s.CSR[mstateen+addr%4]&enableState == 0 {
			return 0, s.illegal()
		}
		if s.Virtual && s.CSR[hstateen+addr%4]&enableState == 0 {
			return 0, s.virtualInstruction()
		}
	}
	if level != 0 && (s.Priv == ModeU || level == 2 && s.Virtual) {
		if s.Virtual {
			if _, ok := s.readCSR(addr); ok {
				return 0, s.virtualInstruction()
			}
		}
		return 0, s.illegal()
	}
	if !s.Virtual {
		return addr, nil
	}
	if addr >= cycle && addr < cycle+32 {
		mask := uint64(1) << (addr - cycle)
		if s.CSR[mcounteren]&mask != 0 && (s.CSR[hcounteren]&mask == 0 ||
			s.Priv == ModeU && s.CSR[scounteren]&mask == 0) {
			return 0, s.virtualInstruction()
		}
	}
	switch addr {
	case satp:
		if s.CSR[hstatus]&tvm != 0 {
			return 0, s.virtualInstruction()
		}
	case stimecmp:
		if s.CSR[menvcfg]&stce == 0 || s.CSR[mcounteren]&2 == 0 {
			return 0, s.illegal()
		}
		if s.CSR[henvcfg]&stce == 0 || s.CSR[hcounteren]&2 == 0 {
			return 0, s.virtualInstruction()
		}
	case sstatus, sie, stvec, sscratch, sepc, scause, stval, sip:
	default:
		return addr, nil
	}
	return addr + 0x100, nil
}

// GEILEN=0，外部中断由 HS 通过 hvip 注入。VS 看到的位号与普通 S 模式相同。
func (c *CPU) vsIRQs(bits uint64) uint64 {
	bits &= c.CSR[hideleg] & c.CSR[mideleg]
	return (bits&vsInterrupts)>>1 | bits&lcofi
}

func (c *CPU) readStateEn(addr uint32) uint64 {
	base, n := addr&^3, addr%4
	if base == sstateen {
		return 0 // 当前没有由 sstateen 开关的可选用户态状态。
	}
	v := c.CSR[addr]
	if base == hstateen {
		v &= c.CSR[mstateen+n]
	}
	return v
}
