package cpu

type instruction uint32

func (i instruction) rd() uint32     { return uint32(i>>7) & 31 }
func (i instruction) rs1() uint32    { return uint32(i>>15) & 31 }
func (i instruction) rs2() uint32    { return uint32(i>>20) & 31 }
func (i instruction) funct3() uint32 { return uint32(i>>12) & 7 }

// 偏移量按二进制补码扩展到 64 位，可以直接与地址相加。
func sext(x uint64, width int) uint64 { return uint64(int64(x<<(64-width)) >> (64 - width)) }
func (i instruction) immI() uint64    { return sext(uint64(i>>20), 12) }
func (i instruction) immU() uint64    { return sext(uint64(i&0xfffff000), 32) }
func (i instruction) immS() uint64    { return sext(uint64(i>>25<<5)|uint64(i.rd()), 12) }
func (i instruction) immB() uint64 {
	// imm[12|11|10:5|4:1|0]，最低位恒为 0。
	return sext(uint64((i>>31)<<12|(i>>7&1)<<11|(i>>25&63)<<5|(i>>8&15)<<1), 13)
}
func (i instruction) immJ() uint64 {
	return sext(uint64((i>>31)<<20|i&0xff000|(i>>20&1)<<11|(i>>21&1023)<<1), 21)
}

type handler func(*step) error

type decoded struct {
	i instruction // 可直接交给执行函数的 32 位编码
	// 压缩栈指令的寄存器号、访问类型和相对 sp 的字节偏移。其他指令留零。
	reg, stack byte
	offset     uint16
	run        handler
}

type operation struct {
	mask, match instruction
	execute     handler
}

// 每个扩展在自己的文件中维护表。固定编码位与指令速查表一致。
var byOpcode [128][]operation
var compressedTable [1 << 16]decoded

func init() {
	// 先按低 7 位分组，保持原表中各指令的匹配顺序。
	for _, table := range [][]operation{integerOps, mulOps, atomicOps, systemOps, floatOps, vectorOps, bitOps, extraOps, hypervisorOps} {
		for _, op := range table {
			// 若掩码同时覆盖 OP 和 OP-32，两个桶都需要这一条。
			for opcode := range byOpcode {
				if instruction(opcode)&op.mask == op.match&127 {
					byOpcode[opcode] = append(byOpcode[opcode], op)
				}
			}
		}
	}
	// 压缩指令只有 16 位，展开结果和 PC 无关。初始化一次，所有 hart 共用。
	for raw := range compressedTable {
		if raw&3 != 3 {
			i := expand(instruction(raw))
			d := decoded{i: i, run: decode(i)}
			switch raw & 0xe003 {
			case 0x6002: // C.LDSP，rd=0 非法，rd=2 会改变后续指令的基址。
				if rd := i.rd(); rd != 0 && rd != 2 {
					d.reg, d.stack, d.offset, d.run = byte(rd), readPerm, uint16(i.immI()), stackOp
				}
			case 0xe002: // C.SDSP
				d.reg, d.stack, d.offset, d.run = byte(i.rs2()), writePerm, uint16(i.immS()), stackOp
			}
			compressedTable[raw] = d
		}
	}
}

func decode(i instruction) handler {
	for _, op := range byOpcode[i&127] {
		if i&op.mask == op.match {
			return op.execute
		}
	}
	return (*step).illegal
}
