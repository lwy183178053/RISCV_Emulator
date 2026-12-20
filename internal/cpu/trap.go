package cpu

import "fmt"

// Exception 保存同步异常和中断。Code、Value 分别对应 xcause、xtval。
type Exception struct {
	Code, Value uint64
	Reason      string
}

func (e *Exception) Error() string {
	return fmt.Sprintf("%s (cause=%d, tval=%#x)", e.Reason, e.Code, e.Value)
}
func fault(code, value uint64, reason string) error { return &Exception{code, value, reason} }
func ecall(s *step) error                           { return fault(8+uint64(s.Priv), 0, "ECALL") }
func ebreak(s *step) error                          { return fault(3, s.PC, "EBREAK") }

func (s *step) illegal() error {
	raw := s.raw
	if raw&3 != 3 {
		raw &= 0xffff // 压缩指令只占低半字，其他编码最多报告 ILEN（32 位）。
	}
	return fault(2, uint64(raw), "非法指令或权限不足")
}

// 保存原权限和中断使能位，交给 MRET 或 SRET 恢复。
func (c *CPU) takeTrap(e *Exception) bool {
	status := c.CSR[mstatus]
	code := e.Code &^ interruptBit
	delegated := c.CSR[medeleg]
	if e.Code&interruptBit != 0 {
		delegated = c.CSR[mideleg]
	}
	supervisor := c.Priv != ModeM && delegated&(1<<code) != 0
	vector := c.CSR[mtvec]
	if supervisor {
		vector = c.CSR[stvec]
	}
	base := vector &^ 3
	// 本机物理地址 0 没有固件，但 S 模式可将虚拟地址 0 映射到有效代码。
	if !supervisor && base == 0 {
		return false
	}
	// 本机把陷阱入口也算作一个周期，但这一步没有指令完成。
	if c.CSR[mcountinhibit]&1 == 0 {
		c.CSR[mcycle]++
	}
	if e.Code&interruptBit != 0 && vector&3 == 1 {
		base += code * 4
	}
	if supervisor {
		c.CSR[sepc], c.CSR[scause], c.CSR[stval] = c.PC, e.Code, e.Value
		c.CSR[mstatus] = status&^(spp|sPIE|sIE) | (status&sIE)<<4 | uint64(c.Priv)<<8
		c.PC, c.Priv = base, ModeS
	} else {
		c.CSR[mepc], c.CSR[mcause], c.CSR[mtval] = c.PC, e.Code, e.Value
		c.CSR[mstatus] = status&^(mpp|mPIE|mIE) | (status&mIE)<<4 | uint64(c.Priv)<<11
		c.PC, c.Priv = base, ModeM
	}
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
	s.CSR[mstatus] = v&^(mpp|mIE) | mPIE | (v&mPIE)>>4
	s.Priv = mode
	s.next = s.CSR[mepc] &^ 1
	return nil
}
func sret(s *step) error {
	v := s.CSR[mstatus]
	if s.Priv == ModeU || s.Priv == ModeS && v&tsr != 0 {
		return s.illegal()
	}
	s.Priv = Privilege((v & spp) >> 8)
	s.CSR[mstatus] = v&^(spp|sIE|mprv) | sPIE | (v&sPIE)>>4
	s.next = s.CSR[sepc] &^ 1
	return nil
}

// 只有合法的 WFI 才能让本次单步进入空闲状态。
func wfi(s *step) error {
	if s.Priv == ModeU || s.Priv == ModeS && s.CSR[mstatus]&tw != 0 {
		return s.illegal()
	}
	s.idle = true
	return nil
}
func sfenceVMA(s *step) error {
	if s.Priv == ModeU || s.Priv == ModeS && s.CSR[mstatus]&tvm != 0 {
		return s.illegal()
	}
	// 清空本 hart 的地址转换缓存，允许比 rs1 和 rs2 指定的范围更大。
	s.flushTLB()
	return nil
}
