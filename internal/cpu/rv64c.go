package cpu

// 紧凑寄存器 a、b 只占 3 位，映射到寄存器 8 至 15。
type compressed struct {
	raw        instruction
	rd, rs2    instruction
	a, b       instruction
	imm, shamt instruction
}

// 同一组内优先匹配更具体的编码，例如 C.EBREAK、C.JALR、C.ADD。
var compressedOps = []struct {
	mask, match instruction
	expand      func(compressed) instruction
}{
	{0xFFFF, 0x9002, func(c compressed) instruction { return 0x00100073 }},                        // C.EBREAK
	{0xF8FF, 0x6081, func(c compressed) instruction { return 0x13 }},                              // Zcmop，保留的 C.LUI 编码
	{0xFC03, 0x8000, func(c compressed) instruction { return c.load(0x4003, c.byteOffset()) }},    // C.LBU
	{0xFC43, 0x8400, func(c compressed) instruction { return c.load(0x5003, c.field(5, 5, 1)) }},  // C.LHU
	{0xFC43, 0x8440, func(c compressed) instruction { return c.load(0x1003, c.field(5, 5, 1)) }},  // C.LH
	{0xFC03, 0x8800, func(c compressed) instruction { return c.store(0x23, c.byteOffset()) }},     // C.SB
	{0xFC43, 0x8C00, func(c compressed) instruction { return c.store(0x1023, c.field(5, 5, 1)) }}, // C.SH
	{0xFC63, 0x9C41, func(c compressed) instruction { return rType(0x02000033, c.a, c.a, c.b) }},  // C.MUL
	{0xFC63, 0x9C61, compressed.unary},
	{0xFC63, 0x8C01, func(c compressed) instruction { return rType(0x40000033, c.a, c.a, c.b) }}, // C.SUB
	{0xFC63, 0x8C21, func(c compressed) instruction { return rType(0x4033, c.a, c.a, c.b) }},     // C.XOR
	{0xFC63, 0x8C41, func(c compressed) instruction { return rType(0x6033, c.a, c.a, c.b) }},     // C.OR
	{0xFC63, 0x8C61, func(c compressed) instruction { return rType(0x7033, c.a, c.a, c.b) }},     // C.AND
	{0xFC63, 0x9C01, func(c compressed) instruction { return rType(0x4000003B, c.a, c.a, c.b) }}, // C.SUBW
	{0xFC63, 0x9C21, func(c compressed) instruction { return rType(0x3b, c.a, c.a, c.b) }},       // C.ADDW
	{0xF07F, 0x8002, compressed.jr}, // C.JR
	{0xF07F, 0x9002, func(c compressed) instruction { return iType(0x67, 1, c.rd, 0) }},                 // C.JALR
	{0xF003, 0x8002, func(c compressed) instruction { return rType(0x33, c.rd, 0, c.rs2) }},             // C.MV
	{0xF003, 0x9002, func(c compressed) instruction { return rType(0x33, c.rd, c.rd, c.rs2) }},          // C.ADD
	{0xEF83, 0x0001, func(c compressed) instruction { return 0x13 }},                                    // C.NOP
	{0xEF83, 0x6101, compressed.addi16sp},                                                               // C.ADDI16SP
	{0xEC03, 0x8801, func(c compressed) instruction { return iType(0x7013, c.a, c.a, c.imm) }},          // C.ANDI
	{0xEC03, 0x8001, func(c compressed) instruction { return iType(0x5013, c.a, c.a, c.shamt) }},        // C.SRLI
	{0xEC03, 0x8401, func(c compressed) instruction { return iType(0x5013, c.a, c.a, c.shamt|0x400) }},  // C.SRAI
	{0xE003, 0x0000, compressed.addi4spn},                                                               // C.ADDI4SPN
	{0xE003, 0x4000, func(c compressed) instruction { return c.load(0x2003, c.lwOffset()) }},            // C.LW
	{0xE003, 0xC000, func(c compressed) instruction { return c.store(0x2023, c.lwOffset()) }},           // C.SW
	{0xE003, 0x0001, func(c compressed) instruction { return iType(0x13, c.rd, c.rd, c.imm) }},          // C.ADDI
	{0xE003, 0x4001, func(c compressed) instruction { return iType(0x13, c.rd, 0, c.imm) }},             // C.LI
	{0xE003, 0x6001, compressed.lui},                                                                    // C.LUI
	{0xE003, 0xA001, compressed.jump},                                                                   // C.J
	{0xE003, 0xC001, func(c compressed) instruction { return c.branch(0x63) }},                          // C.BEQZ
	{0xE003, 0xE001, func(c compressed) instruction { return c.branch(0x1063) }},                        // C.BNEZ
	{0xE003, 0x4002, func(c compressed) instruction { return c.stackLoad(0x2003, c.lwspOffset()) }},     // C.LWSP
	{0xE003, 0xC002, func(c compressed) instruction { return sType(0x2023, 2, c.rs2, c.swspOffset()) }}, // C.SWSP
	{0xE003, 0x6000, func(c compressed) instruction { return c.load(0x3003, c.ldOffset()) }},            // C.LD
	{0xE003, 0xE000, func(c compressed) instruction { return c.store(0x3023, c.ldOffset()) }},           // C.SD
	{0xE003, 0x2001, compressed.addiw},                                                                  // C.ADDIW
	{0xE003, 0x0002, func(c compressed) instruction { return iType(0x1013, c.rd, c.rd, c.shamt) }},      // C.SLLI
	{0xE003, 0x6002, func(c compressed) instruction { return c.stackLoad(0x3003, c.ldspOffset()) }},     // C.LDSP
	{0xE003, 0xE002, func(c compressed) instruction { return sType(0x3023, 2, c.rs2, c.sdspOffset()) }}, // C.SDSP
	{0xE003, 0x2000, func(c compressed) instruction { return c.load(0x3007, c.ldOffset()) }},            // C.FLD
	{0xE003, 0xA000, func(c compressed) instruction { return c.store(0x3027, c.ldOffset()) }},           // C.FSD
	{0xE003, 0x2002, func(c compressed) instruction { return iType(0x3007, c.rd, 2, c.ldspOffset()) }},  // C.FLDSP
	{0xE003, 0xA002, func(c compressed) instruction { return sType(0x3027, 2, c.rs2, c.sdspOffset()) }}, // C.FSDSP
}

func expand(raw instruction) instruction {
	c := compressed{raw: raw, rd: raw >> 7 & 31, rs2: raw >> 2 & 31,
		a: 8 + (raw >> 7 & 7), b: 8 + (raw >> 2 & 7)}
	c.shamt = c.rs2 | c.field(12, 12, 5)
	c.imm = instruction(sext(uint64(c.shamt), 6))
	for _, op := range compressedOps {
		if raw&op.mask == op.match {
			return op.expand(c)
		}
	}
	return 0
}

// field 取压缩指令的 [hi:lo] 位，搬到立即数的第 dst 位开始的位置。
func (c compressed) field(hi, lo, dst int) instruction {
	return ((c.raw >> lo) & ((1 << (hi - lo + 1)) - 1)) << dst
}
func (c compressed) byteOffset() instruction { return c.field(6, 6, 0) | c.field(5, 5, 1) }

func (c compressed) unary() instruction {
	// Zcb 依次为 zext.b、sext.b、zext.h、sext.h、zext.w 和 not。
	op := [8]instruction{0x0ff07013, 0x60401013, 0x0800403b, 0x60501013, 0x0800003b, 0xfff04013}[c.raw>>2&7]
	if op == 0 {
		return 0
	}
	return rType(op, c.a, c.a, 0)
}
func iType(op, rd, rs1, imm instruction) instruction { return op | rd<<7 | rs1<<15 | imm<<20 }
func rType(op, rd, rs1, rs2 instruction) instruction { return op | rd<<7 | rs1<<15 | rs2<<20 }
func sType(op, rs1, rs2, imm instruction) instruction {
	return op | rs1<<15 | rs2<<20 | (imm&31)<<7 | (imm>>5)<<25
}
func (c compressed) load(op, off instruction) instruction  { return iType(op, c.b, c.a, off) }
func (c compressed) store(op, off instruction) instruction { return sType(op, c.a, c.b, off) }
func (c compressed) lwOffset() instruction {
	return c.field(5, 5, 6) | c.field(12, 10, 3) | c.field(6, 6, 2)
}
func (c compressed) ldOffset() instruction { return c.field(6, 5, 6) | c.field(12, 10, 3) }
func (c compressed) lwspOffset() instruction {
	return c.field(3, 2, 6) | c.field(12, 12, 5) | c.field(6, 4, 2)
}
func (c compressed) ldspOffset() instruction {
	return c.field(4, 2, 6) | c.field(12, 12, 5) | c.field(6, 5, 3)
}
func (c compressed) swspOffset() instruction { return c.field(8, 7, 6) | c.field(12, 9, 2) }
func (c compressed) sdspOffset() instruction { return c.field(9, 7, 6) | c.field(12, 10, 3) }

// 保留编码返回 0，由取指阶段统一报告非法指令。
func (c compressed) stackLoad(op, off instruction) instruction {
	if c.rd == 0 {
		return 0
	}
	return iType(op, c.rd, 2, off)
}
func (c compressed) addi4spn() instruction {
	off := c.field(10, 7, 6) | c.field(12, 11, 4) | c.field(5, 5, 3) | c.field(6, 6, 2)
	if off == 0 {
		return 0
	}
	return iType(0x13, c.b, 2, off)
}
func (c compressed) addi16sp() instruction {
	off := c.field(12, 12, 9) | c.field(4, 3, 7) | c.field(5, 5, 6) | c.field(2, 2, 5) | c.field(6, 6, 4)
	if off == 0 {
		return 0
	}
	return iType(0x13, 2, 2, instruction(sext(uint64(off), 10)))
}
func (c compressed) lui() instruction {
	if c.imm == 0 {
		return 0
	}
	return 0x37 | c.rd<<7 | c.imm<<12
}
func (c compressed) addiw() instruction {
	if c.rd == 0 {
		return 0
	}
	return iType(0x1b, c.rd, c.rd, c.imm)
}
func (c compressed) jr() instruction {
	if c.rd == 0 {
		return 0
	}
	return iType(0x67, 0, c.rd, 0)
}
func (c compressed) jump() instruction {
	off := c.field(12, 12, 11) | c.field(8, 8, 10) | c.field(10, 9, 8) | c.field(6, 6, 7) |
		c.field(7, 7, 6) | c.field(2, 2, 5) | c.field(11, 11, 4) | c.field(5, 3, 1)
	v := instruction(sext(uint64(off), 12))
	return 0x6f | (v&0x100000)<<11 | (v&0x7fe)<<20 | (v&0x800)<<9 | v&0xff000
}
func (c compressed) branch(op instruction) instruction {
	off := c.field(12, 12, 8) | c.field(6, 5, 6) | c.field(2, 2, 5) | c.field(11, 10, 3) | c.field(4, 3, 1)
	v := instruction(sext(uint64(off), 9))
	return op | c.a<<15 | (v&0x1000)<<19 | (v&0x7e0)<<20 | (v&0x1e)<<7 | (v&0x800)>>4
}
