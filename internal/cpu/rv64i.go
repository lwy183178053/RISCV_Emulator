package cpu

var integerOps = []operation{
	{0x0000707F, 0x00000013, immediate(add)},   // ADDI
	{0xFE00707F, 0x00000033, register(add)},    // ADD
	{0xFE00707F, 0x40000033, register(sub)},    // SUB
	{0x0000007F, 0x00000037, lui},              // LUI
	{0x0000007F, 0x00000017, auipc},            // AUIPC
	{0x0000007F, 0x0000006F, jal},              // JAL
	{0x0000707F, 0x00000067, jalr},             // JALR
	{0x0000707F, 0x00000063, branch(equal)},    // BEQ
	{0x0000707F, 0x00001063, branch(unequal)},  // BNE
	{0x0000707F, 0x00004063, branch(less)},     // BLT
	{0x0000707F, 0x00005063, branch(atLeast)},  // BGE
	{0x0000707F, 0x00006063, branch(lessU)},    // BLTU
	{0x0000707F, 0x00007063, branch(atLeastU)}, // BGEU
	{0x0000707F, 0x00000003, load(1, true)},    // LB
	{0x0000707F, 0x00001003, load(2, true)},    // LH
	{0x0000707F, 0x00002003, load(4, true)},    // LW
	{0x0000707F, 0x00004003, load(1, false)},   // LBU
	{0x0000707F, 0x00005003, load(2, false)},   // LHU
	{0x0000707F, 0x00000023, store(1)},         // SB
	{0x0000707F, 0x00001023, store(2)},         // SH
	{0x0000707F, 0x00002023, store(4)},         // SW
	{0x0000707F, 0x00002013, immediate(slt)},   // SLTI
	{0x0000707F, 0x00003013, immediate(sltu)},  // SLTIU
	{0x0000707F, 0x00004013, immediate(xor)},   // XORI
	{0x0000707F, 0x00006013, immediate(or)},    // ORI
	{0x0000707F, 0x00007013, immediate(and)},   // ANDI
	{0xFE00707F, 0x00001033, register(sll)},    // SLL
	{0xFE00707F, 0x00002033, register(slt)},    // SLT
	{0xFE00707F, 0x00003033, register(sltu)},   // SLTU
	{0xFE00707F, 0x00004033, register(xor)},    // XOR
	{0xFE00707F, 0x00005033, register(srl)},    // SRL
	{0xFE00707F, 0x40005033, register(sra)},    // SRA
	{0xFE00707F, 0x00006033, register(or)},     // OR
	{0xFE00707F, 0x00007033, register(and)},    // AND
	{0x0000707F, 0x0000000F, fence},            // FENCE
	{0xFFFFFFFF, 0x00000073, ecall},            // ECALL
	{0xFFFFFFFF, 0x00100073, ebreak},           // EBREAK
	{0x0000707F, 0x00006003, load(4, false)},   // LWU
	{0x0000707F, 0x00003003, load(8, true)},    // LD
	{0x0000707F, 0x00003023, store(8)},         // SD
	{0xFC00707F, 0x00001013, immediate(sll)},   // SLLI
	{0xFC00707F, 0x00005013, immediate(srl)},   // SRLI
	{0xFC00707F, 0x40005013, immediate(sra)},   // SRAI
	{0x0000707F, 0x0000001B, immediate(addw)},  // ADDIW
	{0xFE00707F, 0x0000101B, immediate(sllw)},  // SLLIW
	{0xFE00707F, 0x0000501B, immediate(srlw)},  // SRLIW
	{0xFE00707F, 0x4000501B, immediate(sraw)},  // SRAIW
	{0xFE00707F, 0x0000003B, register(addw)},   // ADDW
	{0xFE00707F, 0x4000003B, register(subw)},   // SUBW
	{0xFE00707F, 0x0000103B, register(sllw)},   // SLLW
	{0xFE00707F, 0x0000503B, register(srlw)},   // SRLW
	{0xFE00707F, 0x4000503B, register(sraw)},   // SRAW
}

type binaryOp func(a, b uint64) uint64

// 两类指令只在第二个操作数的来源上有区别。
func register(fn binaryOp) handler {
	return func(s *step) error { return s.putX(fn(s.src1(), s.src2())) }
}
func immediate(fn binaryOp) handler {
	return func(s *step) error { return s.putX(fn(s.src1(), s.i.immI())) }
}
func bit(ok bool) uint64 {
	if ok {
		return 1
	}
	return 0
}
func add(a, b uint64) uint64  { return a + b }
func sub(a, b uint64) uint64  { return a - b }
func xor(a, b uint64) uint64  { return a ^ b }
func or(a, b uint64) uint64   { return a | b }
func and(a, b uint64) uint64  { return a & b }
func slt(a, b uint64) uint64  { return bit(int64(a) < int64(b)) }
func sltu(a, b uint64) uint64 { return bit(a < b) }
func sll(a, b uint64) uint64  { return a << (b & 63) }
func srl(a, b uint64) uint64  { return a >> (b & 63) }
func sra(a, b uint64) uint64  { return uint64(int64(a) >> (b & 63)) }

// W 指令先算低 32 位，再把 bit 31 扩展到高位。
func word(v uint64) uint64    { return uint64(int32(v)) }
func addw(a, b uint64) uint64 { return word(a + b) }
func subw(a, b uint64) uint64 { return word(a - b) }
func sllw(a, b uint64) uint64 { return word(a << (b & 31)) }
func srlw(a, b uint64) uint64 { return word(uint64(uint32(a) >> (b & 31))) }
func sraw(a, b uint64) uint64 { return uint64(int32(a) >> (b & 31)) }
func lui(s *step) error       { return s.putX(s.i.immU()) }
func auipc(s *step) error     { return s.putX(s.PC + s.i.immU()) }

func equal(a, b uint64) bool    { return a == b }
func unequal(a, b uint64) bool  { return a != b }
func less(a, b uint64) bool     { return int64(a) < int64(b) }
func atLeast(a, b uint64) bool  { return int64(a) >= int64(b) }
func lessU(a, b uint64) bool    { return a < b }
func atLeastU(a, b uint64) bool { return a >= b }

func branch(test func(uint64, uint64) bool) handler {
	return func(s *step) error {
		if test(s.src1(), s.src2()) {
			s.next = s.PC + s.i.immB()
		}
		return nil
	}
}
func jal(s *step) error {
	link := s.next
	s.next = s.PC + s.i.immJ()
	return s.putX(link)
}
func jalr(s *step) error {
	// rd 可以等于 rs1，先算目标再写返回地址。
	link := s.next
	s.next = (s.src1() + s.i.immI()) &^ 1
	return s.putX(link)
}

func load(size int, signed bool) handler {
	return func(s *step) error {
		addr := s.src1() + s.i.immI()
		v, err := s.read(addr, size, readPerm)
		if err != nil {
			return err
		}
		if signed {
			v = sext(v, size*8)
		}
		return s.putX(v)
	}
}
func store(size int) handler {
	return func(s *step) error { return s.store(s.src1()+s.i.immS(), size, s.src2()) }
}

// RAM 和 MMIO 都同步完成，取指会检查物理页版本，没有待提交的写缓冲。
func fence(s *step) error { return nil }
