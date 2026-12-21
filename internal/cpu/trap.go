package cpu

import "fmt"

// Exception 保存同步异常和中断。Code、Value 分别对应 xcause、xtval。
type Exception struct {
	Code, Value uint64
	Reason      string
	gpa, inst   uint64 // G 阶段异常额外报告 htval / htinst。
	gva         bool
}

func (e *Exception) Error() string {
	return fmt.Sprintf("%s (cause=%d, tval=%#x)", e.Reason, e.Code, e.Value)
}
func fault(code, value uint64, reason string) error {
	return &Exception{Code: code, Value: value, Reason: reason}
}
func ecall(s *step) error {
	if s.Virtual && s.Priv == ModeS {
		return fault(10, 0, "VS ECALL")
	}
	return fault(8+uint64(s.Priv), 0, "ECALL")
}
func ebreak(s *step) error { return fault(3, s.PC, "EBREAK") }

func (s *step) illegal() error {
	raw := s.raw
	if raw&3 != 3 {
		raw &= 0xffff // 压缩指令只占低半字，其他编码最多报告 ILEN（32 位）。
	}
	return fault(2, uint64(raw), "非法指令或权限不足")
}

func (s *step) virtualInstruction() error {
	return fault(22, uint64(s.raw), "虚拟指令")
}

func (c *CPU) guestAccess(perm byte) bool {
	if perm == executePerm {
		return c.Virtual
	}
	if c.hlv {
		return true
	}
	if c.CSR[mstatus]&mprv != 0 {
		return c.CSR[mstatus]&mpv != 0 && c.effective(perm) != ModeM
	}
	return c.Virtual
}

// 陷阱先判断 M→HS 委派，再判断 HS→VS。只有来自 VS/VU 的陷阱才能交给 VS。
func (c *CPU) takeTrap(e *Exception) bool {
	status := c.CSR[mstatus]
	cause, code := e.Code, e.Code&^interruptBit
	irq := cause&interruptBit != 0
	m, h := c.CSR[medeleg], c.CSR[hedeleg]
	if irq {
		m, h = c.CSR[mideleg], c.CSR[hideleg]
	}
	toS := c.Priv != ModeM && m&(1<<code) != 0
	toVS := toS && c.Virtual && h&(1<<code) != 0
	vector := c.CSR[mtvec]
	if toVS {
		vector = c.CSR[vstvec]
		if irq && vsInterrupts&(uint64(1)<<code) != 0 {
			code--
			cause--
		}
	} else if toS {
		vector = c.CSR[stvec]
	}
	base := vector &^ 3
	// 物理地址 0 没有固件，但 HS 和 VS 都可以将虚拟地址 0 映射到代码。
	if !toS && base == 0 {
		return false
	}
	if c.CSR[mcountinhibit]&1 == 0 {
		c.CSR[mcycle]++
	}
	if c.hpmMask != 0 {
		c.countEvents(c.inhibited(), 1, false)
	}
	if irq && vector&3 == 1 {
		base += code * 4
	}

	guestAddr := e.gva
	if !irq {
		switch code {
		case 0, 1, 3, 12, 20:
			guestAddr = c.Virtual
		case 4, 5, 6, 7, 13, 15, 21, 23:
			guestAddr = guestAddr || c.guestAccess(readPerm)
		}
	}
	if toS {
		var bank uint32
		if toVS {
			bank = 0x100
			status = c.CSR[vsstatus]
		} else {
			hstatusVal := c.CSR[hstatus] &^ (spv | hgva)
			if c.Virtual {
				hstatusVal = hstatusVal&^spvp | spv | uint64(c.Priv)<<8
			}
			if guestAddr {
				hstatusVal |= hgva
			}
			c.CSR[hstatus] = hstatusVal
			c.CSR[htval], c.CSR[htinst] = e.gpa, e.inst
		}
		c.CSR[sepc+bank], c.CSR[scause+bank], c.CSR[stval+bank] = c.PC, cause, e.Value
		status = status&^(spp|sPIE|sIE) | (status&sIE)<<4 | uint64(c.Priv)<<8
		if toVS {
			c.CSR[vsstatus] = status
		} else {
			c.CSR[mstatus] = status
		}
		c.Priv = ModeS
	} else {
		c.CSR[mepc], c.CSR[mcause], c.CSR[mtval] = c.PC, cause, e.Value
		c.CSR[mtval2], c.CSR[mtinst] = e.gpa, e.inst
		status = status&^(mpp|mPIE|mIE|mpv|mgva) | (status&mIE)<<4 | uint64(c.Priv)<<11
		if c.Virtual {
			status |= mpv
		}
		if guestAddr {
			status |= mgva
		}
		c.CSR[mstatus] = status
		c.Priv = ModeM
	}
	c.setVirtual(toVS)
	c.PC = base
	return true
}

func mret(s *step) error {
	if s.Priv != ModeM {
		return s.illegal()
	}
	v := s.CSR[mstatus]
	mode := Privilege((v & mpp) >> 11)
	if mode == 2 {
		return s.illegal()
	}
	if mode != ModeM {
		v &^= mprv
	}
	s.CSR[mstatus] = v&^(mpp|mIE|mpv) | mPIE | (v&mPIE)>>4
	s.setVirtual(mode != ModeM && v&mpv != 0)
	s.Priv = mode
	s.next = s.CSR[mepc] &^ 1
	return nil
}

func sret(s *step) error {
	if s.Virtual {
		if s.Priv == ModeU || s.CSR[hstatus]&tsr != 0 {
			return s.virtualInstruction()
		}
		v := s.CSR[vsstatus]
		s.Priv = Privilege((v & spp) >> 8)
		s.CSR[vsstatus] = v&^(spp|sIE) | sPIE | (v&sPIE)>>4
		s.next = s.CSR[vsepc] &^ 1
		return nil
	}
	v := s.CSR[mstatus]
	if s.Priv == ModeU || s.Priv == ModeS && v&tsr != 0 {
		return s.illegal()
	}
	s.Priv = Privilege((v & spp) >> 8)
	s.CSR[mstatus] = v&^(spp|sIE|mprv) | sPIE | (v&sPIE)>>4
	s.setVirtual(s.CSR[hstatus]&spv != 0)
	s.CSR[hstatus] &^= spv
	s.next = s.CSR[sepc] &^ 1
	return nil
}

func wfi(s *step) error {
	if s.Priv != ModeM && s.CSR[mstatus]&tw != 0 {
		return s.illegal()
	}
	if s.Virtual && (s.Priv == ModeU || s.CSR[hstatus]&tw != 0) {
		return s.virtualInstruction()
	}
	if s.Priv == ModeU {
		return s.illegal()
	}
	s.idle = true
	return nil
}

func sfenceVMA(s *step) error {
	if s.Virtual && (s.Priv == ModeU || s.CSR[hstatus]&tvm != 0) {
		return s.virtualInstruction()
	}
	if s.Priv == ModeU || !s.Virtual && s.Priv == ModeS && s.CSR[mstatus]&tvm != 0 {
		return s.illegal()
	}
	// 清空本 hart 的地址转换缓存，允许比 rs1 和 rs2 指定的范围更大。
	s.flushTLB()
	return nil
}
