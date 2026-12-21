//go:build windows || linux

package cpu

import (
	"bytes"
	"encoding/binary"
)

// 块内可沿前向条件分支的顺序路径继续翻译，遇到系统操作或页边界停止。
// 其余交还原解释器处理，非法指令也能保留准确的 PC 和原始位。
type nativeOp struct {
	i        instruction
	pc, next uint64
}

func supported(i instruction, direct bool) bool {
	f, top := i.funct3(), i>>25
	switch i & 127 {
	case 0x37, 0x17, 0x6f:
		return true
	case 0x67:
		return f == 0
	case 0x63:
		return f < 2 || f >= 4
	case 3:
		return direct && f < 7
	case 0x23:
		return direct && f < 4
	case 0x13:
		if f == 1 {
			return top>>1 == 0
		}
		if f == 5 {
			return top>>1 == 0 || top>>1 == 16
		}
		return true
	case 0x1b:
		return f == 0 || f == 1 && top == 0 || f == 5 && (top == 0 || top == 32)
	case 0x33, 0x3b:
		if top == 1 {
			return f == 0
		} // MUL、MULW
		if top == 32 {
			return f == 0 || f == 5
		}
		return top == 0 && (i&127 == 0x33 || f == 0 || f == 1 || f == 5)
	}
	return false
}

// 每个 hart 复用自己的编译缓冲。publish 在下一次翻译前把机器码复制到可执行页。
func (e *emitter) translate(pc uint64, data []byte, mode accessMode) (nativeBlock, []byte) {
	b := nativeBlock{pc: pc, mode: mode, hits: hot}
	var ops [48]nativeOp
	var use [32]int
	n, off, branches := 0, 0, 0
	for n < len(ops) && off+2 <= len(data) {
		raw := instruction(binary.LittleEndian.Uint16(data[off:]))
		size, i := 2, compressedTable[raw].i
		if raw&3 == 3 {
			if off+4 > len(data) {
				break
			}
			size, i = 4, instruction(binary.LittleEndian.Uint32(data[off:]))
		}
		if !supported(i, mode != jitParallel) {
			break
		}
		here := pc + uint64(off)
		off += size
		ops[n] = nativeOp{i, here, pc + uint64(off)}
		n++
		op := i & 127
		if op != 0x37 && op != 0x17 && op != 0x6f {
			use[i.rs1()]++
		}
		if op == 0x33 || op == 0x3b || op == 0x23 || op == 0x63 {
			use[i.rs2()]++
		}
		if op != 0x23 && op != 0x63 {
			use[i.rd()]++
		}
		if op == 0x23 {
			b.stores = true
		}
		if op == 0x63 && int64(i.immB()) > 0 && branches < 2 {
			branches++
			continue
		}
		if op == 0x63 || op == 0x6f || op == 0x67 {
			break
		}
	}
	if n < 3 && (n == 0 || ops[n-1].i&127 != 0x63 || ops[n-1].pc+ops[n-1].i.immB() != pc) {
		b.raw = bytes.Clone(data[:min(len(data), off+4)])
		return b, nil
	}
	b.raw, b.count = bytes.Clone(data[:off]), uint8(n)
	*e = emitter{buf: e.buf[:0], exits: e.exits[:0], fixups: e.fixups[:0]}
	// 热寄存器跨循环保留在宿主通用寄存器中。AX、CX、R8、R9 留作临时量。
	use[0] = 0 // x0 是常量，不参与候选寄存器的排序。
	for _, r := range []byte{3, 10, 11, 12, 13, 15} {
		best := 0
		for g := 1; g < 32; g++ {
			if use[g] > use[best] {
				best = g
			}
		}
		if best == 0 {
			break
		}
		use[best] = 0
		e.mapping[best] = r
		e.regMem(0x8b, r, uint32(best))
	}
	loop := len(e.buf)
	for k, op := range ops[:n] {
		switch op.i & 127 {
		case 3, 0x23:
			e.memory(op, k, mode)
		case 0x63, 0x67, 0x6f:
			if k+1 < n {
				// 前向分支跳走时只结算到当前指令，后续的访存不会执行。
				e.bail(e.compare(op.i))
				e.exits = append(e.exits, blockExit{op.pc + op.i.immB(), k + 1, len(e.fixups)})
				continue
			}
			e.control(op, pc, n, loop)
		default:
			e.integer(op)
		}
	}
	last := ops[n-1]
	if op := last.i & 127; op != 0x63 && op != 0x6f && op != 0x67 {
		e.charge(n)
		e.imm(0, last.next)
	}
	// 分支提前跳出或 TLB 未命中时，提交已经执行的部分。
	if len(e.exits) != 0 {
		var done [len(ops) + 1]int // 正常出口，加上每条指令至多一个提前出口。
		done[0] = e.jump(0)
		start := 0
		for i, exit := range e.exits {
			for _, at := range e.fixups[start:exit.end] {
				e.patch(at, len(e.buf))
			}
			start = exit.end
			e.charge(exit.count)
			e.imm(0, exit.pc)
			done[i+1] = e.jump(0)
		}
		for _, at := range done[:len(e.exits)+1] {
			e.patch(at, len(e.buf))
		}
	}
	for g, r := range e.mapping {
		if r != 0 && e.written[g] {
			e.regMem(0x89, r, uint32(g))
		}
	}
	e.emit(0xc3)
	return b, e.buf
}

type blockExit struct {
	pc    uint64
	count int
	end   int // 同一条访存指令的多个失败条件共用出口，记录它们在 fixups 中的终点。
}
type emitter struct {
	buf     []byte
	mapping [32]byte
	written [32]bool
	exits   []blockExit
	fixups  []int
}

func (e *emitter) bail(cc byte)   { e.fixups = append(e.fixups, e.jump(cc)) }
func (e *emitter) emit(b ...byte) { e.buf = append(e.buf, b...) }
func (e *emitter) u32(v uint32)   { e.buf = binary.LittleEndian.AppendUint32(e.buf, v) }
func (e *emitter) imm(dst byte, v uint64) {
	e.emit(0x48, 0xb8+dst)
	e.buf = binary.LittleEndian.AppendUint64(e.buf, v)
}

// RDI 指向 x16。八位有符号偏移覆盖整个通用寄存器组。
func (e *emitter) regMem(op, r byte, g uint32) {
	e.emit(0x48|(r>>3)<<2, op, 0x47|(r&7)<<3, byte(g*8-128))
}
func (e *emitter) mov(dst, src byte) {
	if dst != src {
		e.emit(0x48|(src>>3)<<2|dst>>3, 0x89, 0xc0|(src&7)<<3|dst&7)
	}
}
func (e *emitter) load(tmp byte, g uint32) {
	if g == 0 {
		e.emit(0x31, 0xc0|tmp<<3|tmp)
		return
	}
	if r := e.mapping[g]; r != 0 {
		e.mov(tmp, r)
		return
	}
	e.regMem(0x8b, tmp, g)
}
func (e *emitter) save(g uint32, tmp byte) {
	if g == 0 {
		return
	}
	e.written[g] = true
	if r := e.mapping[g]; r != 0 {
		e.mov(r, tmp)
		return
	}
	e.regMem(0x89, tmp, g)
}
func (e *emitter) charge(n int) {
	if n != 0 {
		e.emit(0x48, 0x83, 0xea, byte(n))
	} // sub rdx,n
}
func (e *emitter) jump(cc byte) int {
	if cc == 0 {
		e.emit(0xe9)
	} else {
		e.emit(0x0f, cc)
	}
	e.u32(0)
	return len(e.buf) - 4
}
func (e *emitter) patch(at, target int) {
	binary.LittleEndian.PutUint32(e.buf[at:], uint32(target-at-4))
}

func (e *emitter) integer(op nativeOp) {
	i := op.i
	if i.rd() == 0 {
		return
	}
	switch i & 127 {
	case 0x37:
		e.imm(0, i.immU())
	case 0x17:
		e.imm(0, op.pc+i.immU())
	default:
		e.load(0, i.rs1())
		word, reg := i&8 != 0, i&32 != 0
		sub := i&(1<<30) != 0
		if reg {
			e.load(1, i.rs2())
		}
		if reg && i>>25 == 1 {
			e.emit(0x48, 0x0f, 0xaf, 0xc1) // imul rax,rcx
		} else {
			switch i.funct3() {
			case 1, 5:
				mod := byte(0xe0)
				if i.funct3() == 5 {
					mod = 0xe8
					if sub {
						mod = 0xf8
					}
				}
				if !word {
					e.emit(0x48)
				}
				if reg {
					e.emit(0xd3, mod)
				} else {
					e.emit(0xc1, mod, byte(i>>20&63))
				}
			case 2, 3:
				if reg {
					e.emit(0x48, 0x39, 0xc8)
				} else {
					e.emit(0x48, 0x3d)
					e.u32(uint32(i.immI()))
				}
				set := byte(0x9c)
				if i.funct3() == 3 {
					set = 0x92
				}
				e.emit(0x0f, set, 0xc0, 0x0f, 0xb6, 0xc0)
			default:
				code := [8]byte{0: 0x01, 4: 0x31, 6: 0x09, 7: 0x21}[i.funct3()]
				if reg {
					if i.funct3() == 0 && sub {
						code = 0x29
					}
					e.emit(0x48, code, 0xc8)
				} else {
					e.emit(0x48, code+4)
					e.u32(uint32(i.immI()))
				}
			}
		}
		if word {
			e.emit(0x48, 0x63, 0xc0)
		}
	}
	e.save(i.rd(), 0)
}

func (e *emitter) compare(i instruction) byte {
	e.load(0, i.rs1())
	e.load(1, i.rs2())
	e.emit(0x48, 0x39, 0xc8)
	return [8]byte{0: 0x84, 1: 0x85, 4: 0x8c, 5: 0x8d, 6: 0x82, 7: 0x83}[i.funct3()]
}

func (e *emitter) control(op nativeOp, base uint64, n, loop int) {
	i := op.i
	e.charge(n)
	if i&127 == 0x67 { // JALR 先取旧 rs1，再写 rd。
		e.load(0, i.rs1())
		e.emit(0x48, 0x05)
		e.u32(uint32(i.immI()))
		e.emit(0x48, 0x83, 0xe0, 0xfe)
		e.imm(1, op.next)
		e.save(i.rd(), 1)
		return
	}
	target := op.pc + i.immJ()
	skip := -1
	if i&127 == 0x63 {
		target = op.pc + i.immB()
		skip = e.jump(e.compare(i) ^ 1)
	} else if i.rd() != 0 {
		e.imm(0, op.next)
		e.save(i.rd(), 0)
	}
	if target == base {
		// 只允许回跳到本块开头，每次都检查剩余指令预算。
		e.emit(0x48, 0x83, 0xfa, byte(n))
		e.patch(e.jump(0x83), loop)
	}
	e.imm(0, target)
	if skip != -1 {
		end := e.jump(0)
		e.patch(skip, len(e.buf))
		e.imm(0, op.next)
		e.patch(end, len(e.buf))
	}
}

// 与 mappedPage 使用相同的索引与完整标签。只有整页 RAM 的标签可命中，
// 跨页、MMIO、权限变化和写当前代码页都会在产生副作用前退出。
func (e *emitter) memory(op nativeOp, k int, mode accessMode) {
	i := op.i
	write := i&127 == 0x23
	size := 1 << (i.funct3() & 3)
	perm, tag, imm := readPerm, byte(32), i.immI()
	if write {
		perm, tag, imm = writePerm, 40, i.immS()
	}
	e.load(0, i.rs1())
	if imm != 0 {
		e.emit(0x48, 0x05)
		e.u32(uint32(imm))
	}
	e.emit(0x89, 0xc1, 0x81, 0xe1)
	e.u32(pageMask) // ecx = 页内偏移
	if size > 1 {
		e.emit(0x81, 0xf9)
		e.u32(uint32(pageSize - size))
		e.bail(0x87)
	}
	e.emit(0x49, 0x89, 0xc0, 0x49, 0xc1, 0xe8, 12) // r8 = 虚拟页号
	e.emit(0x41, 0x81, 0xf0)
	e.u32(uint32(perm) << 7)
	e.emit(0x41, 0x81, 0xe0)
	e.u32(uint32(len((*CPU)(nil).tlb) - 1))
	e.emit(0x49, 0xc1, 0xe0, 4, 0x4c, 0x03, 0x06) // r8 = &tlb[index]
	e.emit(0x48, 0x25)
	e.u32(^uint32(pageMask))
	e.emit(0x48, 0x0b, 0x46, tag, 0x49, 0x3b, 0x00) // cmp rax,[r8]
	e.bail(0x85)
	e.emit(0x4d, 0x8b, 0x40, 8) // r8 = 物理页起点
	if write {
		e.emit(0x4c, 0x3b, 0x46, 24)
		e.bail(0x84)
	}
	e.emit(0x4c, 0x2b, 0x46, 16) // r8 = page-base
	if write && mode == jitAlone {
		// 已有取指副本或保留的物理页必须通过 Go 写入，同时通知其他 hart。
		e.emit(0x4c, 0x89, 0xc0, 0x48, 0xc1, 0xe8, 12) // rax = r8 >> 12
		e.emit(0x4c, 0x8b, 0x4e, 48)                   // r9 = versions
		e.emit(0x49, 0x83, 0x3c, 0xc1, 0)              // cmpq [r9 + rax*8],0
		e.bail(0x85)
	}
	e.emit(0x4c, 0x03, 0x46, 8) // r8 = &ram[page-base]
	if write {
		e.load(0, i.rs2())
		switch size {
		case 1:
			e.emit(0x41, 0x88)
		case 2:
			e.emit(0x66, 0x41, 0x89)
		case 4:
			e.emit(0x41, 0x89)
		case 8:
			e.emit(0x49, 0x89)
		}
	} else {
		switch i.funct3() {
		case 0:
			e.emit(0x49, 0x0f, 0xbe)
		case 1:
			e.emit(0x49, 0x0f, 0xbf)
		case 2:
			e.emit(0x49, 0x63)
		case 3:
			e.emit(0x49, 0x8b)
		case 4:
			e.emit(0x41, 0x0f, 0xb6)
		case 5:
			e.emit(0x41, 0x0f, 0xb7)
		case 6:
			e.emit(0x41, 0x8b)
		}
	}
	e.emit(0x04, 0x08) // [r8+rcx]
	if !write {
		e.save(i.rd(), 0)
	}
	e.exits = append(e.exits, blockExit{op.pc, k, len(e.fixups)})
}
