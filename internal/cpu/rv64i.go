package cpu

var integerOps = []operation{
	{"ADDI", 0x0000707F, 0x00000013, immediate(add)},
	{"ADD", 0xFE00707F, 0x00000033, register(add)},
	{"SUB", 0xFE00707F, 0x40000033, register(sub)},
	{"LUI", 0x0000007F, 0x00000037, lui},
	{"AUIPC", 0x0000007F, 0x00000017, auipc},
	{"JAL", 0x0000007F, 0x0000006F, jal},
	{"JALR", 0x0000707F, 0x00000067, jalr},
	{"BEQ", 0x0000707F, 0x00000063, branch(equal)},
	{"BNE", 0x0000707F, 0x00001063, branch(unequal)},
	{"BLT", 0x0000707F, 0x00004063, branch(less)},
	{"BGE", 0x0000707F, 0x00005063, branch(atLeast)},
	{"BLTU", 0x0000707F, 0x00006063, branch(lessU)},
	{"BGEU", 0x0000707F, 0x00007063, branch(atLeastU)},
	{"LB", 0x0000707F, 0x00000003, load(1, true)},
	{"LH", 0x0000707F, 0x00001003, load(2, true)},
	{"LW", 0x0000707F, 0x00002003, load(4, true)},
	{"LBU", 0x0000707F, 0x00004003, load(1, false)},
	{"LHU", 0x0000707F, 0x00005003, load(2, false)},
	{"SB", 0x0000707F, 0x00000023, store(1)},
	{"SH", 0x0000707F, 0x00001023, store(2)},
	{"SW", 0x0000707F, 0x00002023, store(4)},
	{"SLTI", 0x0000707F, 0x00002013, immediate(slt)},
	{"SLTIU", 0x0000707F, 0x00003013, immediate(sltu)},
	{"XORI", 0x0000707F, 0x00004013, immediate(xor)},
	{"ORI", 0x0000707F, 0x00006013, immediate(or)},
	{"ANDI", 0x0000707F, 0x00007013, immediate(and)},
	{"SLL", 0xFE00707F, 0x00001033, register(sll)},
	{"SLT", 0xFE00707F, 0x00002033, register(slt)},
	{"SLTU", 0xFE00707F, 0x00003033, register(sltu)},
	{"XOR", 0xFE00707F, 0x00004033, register(xor)},
	{"SRL", 0xFE00707F, 0x00005033, register(srl)},
	{"SRA", 0xFE00707F, 0x40005033, register(sra)},
	{"OR", 0xFE00707F, 0x00006033, register(or)},
	{"AND", 0xFE00707F, 0x00007033, register(and)},
	{"FENCE", 0x0000707F, 0x0000000F, fence},
	{"ECALL", 0xFFFFFFFF, 0x00000073, ecall},
	{"EBREAK", 0xFFFFFFFF, 0x00100073, ebreak},
	{"LWU", 0x0000707F, 0x00006003, load(4, false)},
	{"LD", 0x0000707F, 0x00003003, load(8, true)},
	{"SD", 0x0000707F, 0x00003023, store(8)},
	{"SLLI", 0xFC00707F, 0x00001013, immediate(sll)},
	{"SRLI", 0xFC00707F, 0x00005013, immediate(srl)},
	{"SRAI", 0xFC00707F, 0x40005013, immediate(sra)},
	{"ADDIW", 0x0000707F, 0x0000001B, immediate(addw)},
	{"SLLIW", 0xFE00707F, 0x0000101B, immediate(sllw)},
	{"SRLIW", 0xFE00707F, 0x0000501B, immediate(srlw)},
	{"SRAIW", 0xFE00707F, 0x4000501B, immediate(sraw)},
	{"ADDW", 0xFE00707F, 0x0000003B, register(addw)},
	{"SUBW", 0xFE00707F, 0x4000003B, register(subw)},
	{"SLLW", 0xFE00707F, 0x0000103B, register(sllw)},
	{"SRLW", 0xFE00707F, 0x0000503B, register(srlw)},
	{"SRAW", 0xFE00707F, 0x4000503B, register(sraw)},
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

// 单 hart 顺序执行，每次取指都读 RAM，没有写缓冲或指令缓存。
func fence(s *step) error { return nil }
