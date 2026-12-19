package cpu

// Bus 是 CPU 看到的物理地址空间。单元测试也可以只连接一块 RAM。
type Bus interface {
	Read(addr uint64, size int) (uint64, error)
	Write(addr uint64, size int, value uint64) error
	IsRAM(addr uint64, size int) bool
	WriteVersion() uint64
}

// Trace 始终保存原始机器码。压缩指令展开后仍显示原名和原长度。
type Trace struct {
	PC     uint64
	Word   uint32
	Name   string
	RD     uint32
	Length int
	Dest   string // "x"、"f" 或空字符串
}

// next 默认顺序前进，只有跳转、分支和特权返回才改写它。
type step struct {
	*CPU
	bus        Bus
	i          instruction
	next       uint64
	trace      Trace
	writtenCSR uint32 // 显式写计数器时，本条指令不再自动加一
}

func (s *step) src1() uint64 { return s.X[s.i.rs1()] }
func (s *step) src2() uint64 { return s.X[s.i.rs2()] }
func (s *step) putX(value uint64) error {
	s.writeX(s.i.rd(), value)
	s.trace.Dest = "x"
	return nil
}

func (s *step) fetch() error {
	pc := s.PC
	s.trace.PC = pc
	if pc&1 != 0 {
		return fault(0, pc, "取指地址未对齐")
	}
	low, err := s.read(pc, 2, executePerm)
	if err != nil {
		return err
	}
	s.trace.Word = uint32(low)
	s.trace.Length = 2
	if low&3 != 3 {
		s.trace.Name, s.i = expand(instruction(low))
		if s.i == 0 {
			return s.illegal()
		}
		return nil
	}
	if low&31 == 31 {
		return s.illegal()
	}
	high, err := s.read(pc+2, 2, executePerm)
	if err != nil {
		return err
	}
	s.trace.Word |= uint32(high) << 16
	s.trace.Length = 4
	s.i = instruction(s.trace.Word)
	return nil
}

func (s *step) execute() error {
	if err := s.fetch(); err != nil {
		return err
	}
	op := decode(s.i)
	if op == nil {
		return s.illegal()
	}
	if s.trace.Name == "" {
		s.trace.Name = op.name
	}
	s.trace.RD = s.i.rd()
	s.next = s.PC + uint64(s.trace.Length)
	return op.execute(s)
}

// Step 只在成功执行后提交 PC。未配置陷阱入口时把异常交给调用方。
func (c *CPU) Step(bus Bus) (Trace, error) {
	if irq := c.interrupt(); irq != nil {
		trace := Trace{PC: c.PC, Name: "IRQ " + irq.Reason}
		if !c.takeTrap(irq) {
			return trace, irq
		}
		return trace, nil
	}
	if c.scratch == nil {
		c.scratch = &step{}
	}
	s := c.scratch
	*s = step{CPU: c, bus: bus}
	inhibit := c.CSR[mcountinhibit]
	if err := s.execute(); err != nil {
		if ex, ok := err.(*Exception); ok && c.takeTrap(ex) {
			s.trace.Name = "TRAP " + ex.Reason
			return s.trace, nil
		}
		return s.trace, err
	}
	c.PC = s.next
	if inhibit&1 == 0 && s.writtenCSR != mcycle {
		c.CSR[mcycle]++
	}
	if inhibit&4 == 0 && s.writtenCSR != minstret {
		c.CSR[minstret]++
	}
	return s.trace, nil
}
