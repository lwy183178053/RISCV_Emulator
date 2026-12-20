package cpu

import (
	"encoding/binary"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// Bus 是 CPU 看到的物理地址空间。地址转换和权限检查由 CPU 在访问总线前完成。
type Bus interface {
	Read(addr uint64, size int) (uint64, error)
	Write(addr uint64, size int, value uint64) error
	Memory() *memory.RAM
	Time() uint64
}

// raw 是取到的原始字节，压缩指令只占低 16 位。i 是展开后用于执行的编码。
type step struct {
	*CPU
	bus     Bus
	ram     *memory.RAM
	raw, i  instruction
	next    uint64 // 默认顺序前进，分支、跳转和特权返回可改写
	idle    bool   // WFI 暂停当前 hart，其他 hart 仍可运行
	inhibit uint64 // 记录指令执行前的计数开关，写 CSR 时可暂停本次自增
}

func (s *step) src1() uint64 { return s.X[s.i.rs1()] }
func (s *step) src2() uint64 { return s.X[s.i.rs2()] }
func (s *step) putX(value uint64) error {
	if rd := s.i.rd(); rd != 0 {
		s.X[rd] = value
	}
	return nil
}

// 当前执行页。多 hart 按版本检查页内容，按虚拟地址和特权级检查取指权限。
type codePage struct {
	tag uint64
	memory.CodePage
}

// 换页或代码发生变化时重新检查取指权限。PMP 可能只允许访问页内的一部分。
func (s *step) fetch(tag, offset uint64) (instruction, error) {
	if offset&1 != 0 {
		return 0, fault(0, s.PC, "取指地址未对齐")
	}
	if offset <= pageSize-4 {
		s.code.tag = 0
		pa, err := s.resolve(s.PC&^pageMask, pageSize, executePerm)
		if err == nil {
			if code, ok := s.ram.Code(pa, &s.codeCache); ok {
				s.code = codePage{tag, code}
				return instruction(binary.LittleEndian.Uint32(code.Data[offset:])), nil
			}
		}
	}

	// 页末或整页权限不足时按半字读取。压缩指令不访问后一页。
	low, err := s.read(s.PC, 2, executePerm)
	if err != nil || low&3 != 3 || low&31 == 31 {
		return instruction(low), err
	}
	high, err := s.read(s.PC+2, 2, executePerm)
	return instruction(low | high<<16), err
}

func (c *CPU) trap(err error) error {
	if ex, ok := err.(*Exception); ok && c.takeTrap(ex) {
		return nil
	}
	return err
}

// Step 优先响应中断，否则尝试执行一条指令。进入陷阱的这一步不增加 minstret。
func (c *CPU) Step() (bool, error) {
	if pending := c.EnabledInterrupts(); pending != 0 {
		if irq := c.interrupt(pending); irq != nil {
			return false, c.trap(irq)
		}
	}

	s := &c.scratch
	pc := c.PC
	tag := pc&^pageMask | uint64(c.Priv)<<1 | 1 // 同一虚拟页在不同特权级的取指权限可能不同。
	offset := pc & pageMask
	var bits instruction
	if c.code.tag == tag && offset&1 == 0 && offset <= pageSize-4 && !c.code.Changed(s.ram) {
		bits = instruction(binary.LittleEndian.Uint32(c.code.Data[offset:]))
	} else {
		var err error
		bits, err = s.fetch(tag, offset)
		if err != nil {
			return false, c.trap(err)
		}
	}

	var d *decoded
	if bits&3 != 3 {
		d = &compressedTable[bits&0xffff]
		s.next = pc + 2
	} else {
		// 同一 PC 可能换页或被改写，命中缓存仍要核对机器码。
		d = &c.decoded[(pc>>1)%uint64(len(c.decoded))]
		if d.i != bits {
			*d = decoded{bits, decode(bits)}
		}
		s.next = pc + 4
	}
	s.raw, s.i = bits, d.i
	s.idle, s.inhibit = false, c.CSR[mcountinhibit]
	if err := d.run(s); err != nil {
		return false, c.trap(err)
	}
	c.PC = s.next
	if s.inhibit&1 == 0 {
		c.CSR[mcycle]++
	}
	if s.inhibit&4 == 0 {
		c.CSR[minstret]++
	}
	return s.idle, nil
}
