package cpu

// Bus 是 CPU 看到的物理地址空间。地址转换和权限检查由 CPU 在访问总线前完成。
type Bus interface {
	Read(addr uint64, size int) (uint64, error)
	Write(addr uint64, size int, value uint64) error
	IsRAM(addr uint64, size int) bool
	WriteVersion() uint64
}

// raw 保留故障时写入 tval 的原始编码，i 是展开压缩指令后的执行编码。
type step struct {
	*CPU
	bus        Bus
	raw, i     instruction
	next       uint64 // 默认顺序前进，分支、跳转和特权返回可改写
	idle       bool   // WFI 让整机推进到下一次定时事件
	writtenCSR uint32 // 显式写计数器时，本条指令不再自动加一
}

func (s *step) src1() uint64 { return s.X[s.i.rs1()] }
func (s *step) src2() uint64 { return s.X[s.i.rs2()] }
func (s *step) putX(value uint64) error {
	if rd := s.i.rd(); rd != 0 {
		s.X[rd] = value
	}
	return nil
}

// 先取低 16 位。压缩指令可能位于页末，提前读取下一页会误触发页错误。
func (s *step) fetch() error {
	if s.PC&1 != 0 {
		return fault(0, s.PC, "取指地址未对齐")
	}
	low, err := s.read(s.PC, 2, executePerm)
	if err != nil {
		return err
	}
	s.raw = instruction(low)
	s.next = s.PC + 2
	if low&3 != 3 {
		s.i = expand(s.raw)
		return nil
	}
	if low&31 == 31 {
		return s.illegal()
	}
	high, err := s.read(s.next, 2, executePerm)
	if err != nil {
		return err
	}
	s.raw |= instruction(high) << 16
	s.i = s.raw
	s.next += 2
	return nil
}

func (s *step) execute() error {
	if err := s.fetch(); err != nil {
		return err
	}
	run := decode(s.i)
	if run == nil {
		return s.illegal()
	}
	return run(s)
}

// Step 在指令边界优先响应中断。发生异常时由陷阱入口接管 PC，只有执行成功才增加指令计数。
func (c *CPU) Step(bus Bus) (idle bool, err error) {
	if irq := c.interrupt(); irq != nil {
		if !c.takeTrap(irq) {
			return false, irq
		}
		return false, nil
	}
	s := &c.scratch
	*s = step{CPU: c, bus: bus}
	inhibit := c.CSR[mcountinhibit]
	if err := s.execute(); err != nil {
		if ex, ok := err.(*Exception); ok && c.takeTrap(ex) {
			return false, nil
		}
		return false, err
	}
	c.PC = s.next
	if inhibit&1 == 0 && s.writtenCSR != mcycle {
		c.CSR[mcycle]++
	}
	if inhibit&4 == 0 && s.writtenCSR != minstret {
		c.CSR[minstret]++
	}
	return s.idle, nil
}
