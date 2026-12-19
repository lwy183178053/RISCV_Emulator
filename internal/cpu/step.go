package cpu

import "encoding/binary"

// Bus 是 CPU 看到的物理地址空间。地址转换和权限检查由 CPU 在访问总线前完成。
type Bus interface {
	Read(addr uint64, size int) (uint64, error)
	Write(addr uint64, size int, value uint64) error
	IsRAM(addr uint64, size int) bool
	Range(addr, length uint64) ([]byte, error)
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

// 只保存指向完整 4 KiB 页的指针，不复制数据。CPU 或 DMA 改写 RAM 后取指立即可见。
type codePage struct {
	tag  uint64
	data *[pageSize]byte
}

func (s *step) mapCode(page, tag uint64) {
	pa, err := s.resolve(page, pageSize, executePerm)
	if err != nil {
		return
	}
	if data, err := s.bus.Range(pa, pageSize); err == nil {
		s.code = codePage{tag, (*[pageSize]byte)(data)}
	}
}

// 页末或 PMP 只覆盖部分页面时，按半字取指，压缩指令不需要访问后一页。
func (s *step) fetchHalfwords() (instruction, error) {
	low, err := s.read(s.PC, 2, executePerm)
	if err != nil || low&3 != 3 || low&31 == 31 {
		return instruction(low), err
	}
	high, err := s.read(s.PC+2, 2, executePerm)
	return instruction(low | high<<16), err
}

type decoded struct {
	raw, i instruction
	run    handler
}

func (s *step) execute() error {
	if s.PC&1 != 0 {
		return fault(0, s.PC, "取指地址未对齐")
	}
	page, offset := s.PC&^pageMask, s.PC&pageMask
	tag := page | uint64(s.Priv)<<1 | 1 // 相同虚拟页在不同特权级的执行权限不同
	if s.code.tag != tag {
		s.mapCode(page, tag)
	}
	var bits instruction
	if s.code.tag == tag && offset <= pageSize-4 {
		bits = instruction(binary.LittleEndian.Uint32(s.code.data[offset:]))
	} else {
		var err error
		bits, err = s.fetchHalfwords()
		if err != nil {
			return err
		}
	}
	s.raw = bits & 0xffff
	s.next = s.PC + 2
	if bits&3 == 3 {
		if bits&31 == 31 {
			return s.illegal()
		}
		s.raw = bits
		s.next += 2
	}
	// 相同地址可能换页或被改写，每次都核对原始指令。
	slot := (s.PC >> 1) % uint64(len(s.decoded))
	d := &s.decoded[slot]
	if d.raw != s.raw {
		i := s.raw
		if i&3 != 3 {
			i = expand(i)
		}
		*d = decoded{s.raw, i, decode(i)}
	}
	if d.run == nil {
		return s.illegal()
	}
	s.i = d.i
	return d.run(s)
}

// Step 在指令边界优先响应中断。发生异常时由陷阱入口接管 PC，只有执行成功才增加指令计数。
func (c *CPU) Step() (idle bool, err error) {
	if pending := c.EnabledInterrupts(); pending != 0 {
		if irq := c.interrupt(pending); irq != nil {
			if !c.takeTrap(irq) {
				return false, irq
			}
			return false, nil
		}
	}
	s := &c.scratch
	s.idle, s.writtenCSR = false, 0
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
