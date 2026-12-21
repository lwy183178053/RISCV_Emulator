package cpu

import (
	"encoding/binary"
	"sync/atomic"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// Bus 是 CPU 看到的物理地址空间。地址转换和权限检查由 CPU 在访问总线前完成。
type Bus interface {
	Read(addr uint64, size int) (uint64, error)
	Write(addr uint64, size int, value uint64) error
	Memory() *memory.RAM
	Time() uint64
}

// raw 是取到的原始字节。压缩指令占低 16 位，高 16 位可能是下一条。i 是展开后的编码。
type step struct {
	*CPU
	bus     Bus
	ram     *memory.RAM
	raw, i  instruction
	next    uint64 // 默认顺序前进，分支、跳转和特权返回可改写
	idle    bool   // WFI 暂停当前 hart，其他 hart 仍可运行
	fast    bool   // 本执行段可复用普通数据访问的权限标签
	dataTag uint64
	inhibit uint64  // 记录指令执行前的计数开关，写 CSR 时可暂停本次自增
	steps   *uint64 // 主板的执行进度。融合指令也不能越过 end。
	end     uint64
	counted uint64 // 已计入周期和退休指令计数器的步数
	single  uint64 // Step 复用的单步计数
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
	base     uint64
	physical uint64
	priv     Privilege
	memory.CodePage
}

// 换页或代码发生变化时重新检查取指权限。PMP 可能只允许访问页内的一部分。
func (s *step) fetch() (instruction, error) {
	base, offset := s.PC&^pageMask, s.PC&pageMask
	if offset <= pageSize-4 {
		pa, err := s.resolve(base, pageSize, executePerm)
		if err == nil {
			if code, ok := s.ram.Code(pa, &s.codeCache); ok {
				s.code = codePage{base, pa, s.Priv, code}
				return instruction(binary.LittleEndian.Uint32(code.Data[offset:])), nil
			}
		}
	}

	// PMP 可能只放行页内一段。对齐的 32 位指令仍要在同一把锁内完整读取。
	s.code = codePage{}
	if offset&3 == 0 {
		if word, err := s.read(s.PC, 4, executePerm); err == nil {
			return instruction(word), nil
		}
	}
	// 非对齐或页末按半字读取，压缩指令不访问后一页。
	low, err := s.read(s.PC, 2, executePerm)
	if err != nil || low&3 != 3 {
		return instruction(low), err
	}
	high, err := s.read(s.PC+2, 2, executePerm)
	return instruction(low | high<<16), err
}

func (c *CPU) trap(err error, steps *uint64) error {
	if ex, ok := err.(*Exception); ok && c.takeTrap(ex) {
		*steps++
		return nil
	}
	return err
}

// Step 优先响应中断，否则尝试执行一条指令。进入陷阱的这一步不增加 minstret。
func (c *CPU) Step() (bool, error) {
	c.scratch.single = 0
	return c.RunUntil(&c.scratch.single, 1, new(atomic.Uint64), 0)
}

// 普通指令看不到 CSR。只在访问 CSR、退出执行段或进入陷阱前结算一次。
func (s *step) retire() {
	n := *s.steps - s.counted
	s.counted = *s.steps
	if s.hpmMask != 0 {
		s.countEvents(s.inhibit, n, true)
	}
	if s.inhibit&1 == 0 {
		s.CSR[mcycle] += n
	}
	if s.inhibit&4 == 0 {
		s.CSR[minstret] += n
	}
}

func (s *step) finish(err error) (bool, error) {
	s.fast = false
	s.retire()
	if err != nil {
		return false, s.trap(err, s.steps)
	}
	return s.idle, nil
}

// RunUntil 最多执行到本轮的 end 步。每步更新总线进度，让 MMIO 和 time 读到准确时刻。
// changes 记录外设访问次数，seen 是主板上次采样中断时读到的值。
// 外设变化、SYSTEM 指令或陷阱会提前交还控制权，返回值表示是否进入 WFI。
func (c *CPU) RunUntil(steps *uint64, end uint64, changes *atomic.Uint64, seen uint64) (bool, error) {
	c.yield = false
	if *steps >= end {
		return false, nil
	}
	if pending := c.EnabledInterrupts(); pending != 0 {
		if irq := c.interrupt(pending); irq != nil {
			return false, c.trap(irq, steps)
		}
	}

	if changes.Load() != seen {
		end = *steps + 1
	}
	// 顺序执行和跳转都保持半字对齐。陷阱或特权切换会退出循环，入口只检查一次。
	if c.PC&1 != 0 {
		return false, c.trap(fault(0, c.PC, "取指地址未对齐"), steps)
	}
	s := &c.scratch
	s.steps, s.end, s.counted = steps, end, *steps
	s.idle, s.inhibit = false, c.inhibited()
	if c.code.priv != c.Priv || c.code.Changed(s.ram) {
		c.code = codePage{}
	}
	s.fast = c.watch == 0 && !c.masking
	if s.fast {
		s.dataTag = s.accessTag(readPerm) &^ readPerm
	}
	if c.jit != nil && s.fast {
		c.jit.prepare(s)
	}
	leader := true
	for {
		pc := c.PC
		if c.watch&executePerm != 0 && c.breakpoint(pc, executePerm) {
			return s.finish(fault(3, pc, "执行断点"))
		}
		offset := pc - c.code.base // 无符号减法同时检查当前页上下界。
		var bits instruction
		if !c.code.VersionChanged() && c.code.Data != nil && offset <= pageSize-4 {
			bits = instruction(binary.LittleEndian.Uint32(c.code.Data[offset : offset+4]))
		} else {
			var err error
			bits, err = s.fetch()
			if err != nil {
				return s.finish(err)
			}
		}

		if c.jit != nil && leader && c.jit.eligible(s) && c.jit.execute(s) {
			if *steps >= end || changes.Load() != seen {
				return s.finish(nil)
			}
			continue
		}

		var d *decoded
		if bits&3 != 3 {
			d = &compressedTable[bits&0xffff]
			s.next = pc + 2
		} else {
			// 32 位指令按 4 字节选槽。半字对齐、换页或代码改写时，以机器码为准。
			d = &c.decoded[(pc>>2)%uint64(len(c.decoded))]
			if d.i != bits {
				*d = decoded{i: bits, run: decode(bits)}
			}
			s.next = pc + 4
		}
		// ADDI 和展开后等价的压缩指令很常见，直接调用可省去一次间接分派。
		i := d.i
		if i&addiMask == addiCode {
			c.addi(i)
		} else {
			s.raw, s.i = bits, i
			if err := d.run(s); err != nil {
				return s.finish(err)
			}
		}
		c.PC = s.next
		leader = i&0x73 == 0x63 // 分支、JAL、JALR 后从新基本块开始。
		*steps++
		// SYSTEM 可能改变特权级、中断使能或计数开关，下一条指令前要重新检查。
		if *steps >= end || i&0x7f == 0x73 || changes.Load() != seen {
			return s.finish(nil)
		}
	}
}

func (c *CPU) Yielded() bool { return c.yield }
