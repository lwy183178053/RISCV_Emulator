package cpu

const (
	addiMask = 0x707f
	addiCode = 0x0013
)

// 常用指令直接写在表中，避免每次执行时再通过闭包选择运算。
var integerOps = []operation{
	{0x0000007F, 0x00000037, lui},   // LUI
	{0x0000007F, 0x00000017, auipc}, // AUIPC
	{0x0000007F, 0x0000006F, jal},   // JAL
	{0x0000707F, 0x00000067, jalr},  // JALR

	{0x0000707F, 0x00000063, func(s *step) error { return s.branch(s.src1() == s.src2()) }},               // BEQ
	{0x0000707F, 0x00001063, func(s *step) error { return s.branch(s.src1() != s.src2()) }},               // BNE
	{0x0000707F, 0x00004063, func(s *step) error { return s.branch(int64(s.src1()) < int64(s.src2())) }},  // BLT
	{0x0000707F, 0x00005063, func(s *step) error { return s.branch(int64(s.src1()) >= int64(s.src2())) }}, // BGE
	{0x0000707F, 0x00006063, func(s *step) error { return s.branch(s.src1() < s.src2()) }},                // BLTU
	{0x0000707F, 0x00007063, func(s *step) error { return s.branch(s.src1() >= s.src2()) }},               // BGEU

	{0x0000707F, 0x00000003, func(s *step) error { return s.load(1, true) }},  // LB
	{0x0000707F, 0x00001003, func(s *step) error { return s.load(2, true) }},  // LH
	{0x0000707F, 0x00002003, func(s *step) error { return s.load(4, true) }},  // LW
	{0x0000707F, 0x00003003, load64},                                          // LD
	{0x0000707F, 0x00004003, func(s *step) error { return s.load(1, false) }}, // LBU
	{0x0000707F, 0x00005003, func(s *step) error { return s.load(2, false) }}, // LHU
	{0x0000707F, 0x00006003, func(s *step) error { return s.load(4, false) }}, // LWU

	{0x0000707F, 0x00000023, func(s *step) error { return s.store(s.src1()+s.i.immS(), 1, s.src2()) }}, // SB
	{0x0000707F, 0x00001023, func(s *step) error { return s.store(s.src1()+s.i.immS(), 2, s.src2()) }}, // SH
	{0x0000707F, 0x00002023, func(s *step) error { return s.store(s.src1()+s.i.immS(), 4, s.src2()) }}, // SW
	{0x0000707F, 0x00003023, store64}, // SD

	{addiMask, addiCode, func(s *step) error { s.addi(s.i); return nil }},                       // ADDI
	{0x0000707F, 0x00002013, func(s *step) error { return s.putX(slt(s.src1(), s.i.immI())) }},  // SLTI
	{0x0000707F, 0x00003013, func(s *step) error { return s.putX(sltu(s.src1(), s.i.immI())) }}, // SLTIU
	{0x0000707F, 0x00004013, func(s *step) error { return s.putX(s.src1() ^ s.i.immI()) }},      // XORI
	{0x0000707F, 0x00006013, func(s *step) error { return s.putX(s.src1() | s.i.immI()) }},      // ORI
	{0x0000707F, 0x00007013, func(s *step) error { return s.putX(s.src1() & s.i.immI()) }},      // ANDI
	{0xFC00707F, 0x00001013, func(s *step) error { return s.putX(sll(s.src1(), s.i.immI())) }},  // SLLI
	{0xFC00707F, 0x00005013, func(s *step) error { return s.putX(srl(s.src1(), s.i.immI())) }},  // SRLI
	{0xFC00707F, 0x40005013, func(s *step) error { return s.putX(sra(s.src1(), s.i.immI())) }},  // SRAI

	{0xFE00707F, 0x00000033, func(s *step) error { return s.putX(s.src1() + s.src2()) }},      // ADD
	{0xFE00707F, 0x40000033, func(s *step) error { return s.putX(s.src1() - s.src2()) }},      // SUB
	{0xFE00707F, 0x00001033, func(s *step) error { return s.putX(sll(s.src1(), s.src2())) }},  // SLL
	{0xFE00707F, 0x00002033, func(s *step) error { return s.putX(slt(s.src1(), s.src2())) }},  // SLT
	{0xFE00707F, 0x00003033, func(s *step) error { return s.putX(sltu(s.src1(), s.src2())) }}, // SLTU
	{0xFE00707F, 0x00004033, func(s *step) error { return s.putX(s.src1() ^ s.src2()) }},      // XOR
	{0xFE00707F, 0x00005033, func(s *step) error { return s.putX(srl(s.src1(), s.src2())) }},  // SRL
	{0xFE00707F, 0x40005033, func(s *step) error { return s.putX(sra(s.src1(), s.src2())) }},  // SRA
	{0xFE00707F, 0x00006033, func(s *step) error { return s.putX(s.src1() | s.src2()) }},      // OR
	{0xFE00707F, 0x00007033, func(s *step) error { return s.putX(s.src1() & s.src2()) }},      // AND

	{0x0000707F, 0x0000001B, func(s *step) error { return s.putX(addw(s.src1(), s.i.immI())) }}, // ADDIW
	{0xFE00707F, 0x0000101B, func(s *step) error { return s.putX(sllw(s.src1(), s.i.immI())) }}, // SLLIW
	{0xFE00707F, 0x0000501B, func(s *step) error { return s.putX(srlw(s.src1(), s.i.immI())) }}, // SRLIW
	{0xFE00707F, 0x4000501B, func(s *step) error { return s.putX(sraw(s.src1(), s.i.immI())) }}, // SRAIW
	{0xFE00707F, 0x0000003B, func(s *step) error { return s.putX(addw(s.src1(), s.src2())) }},   // ADDW
	{0xFE00707F, 0x4000003B, func(s *step) error { return s.putX(subw(s.src1(), s.src2())) }},   // SUBW
	{0xFE00707F, 0x0000103B, func(s *step) error { return s.putX(sllw(s.src1(), s.src2())) }},   // SLLW
	{0xFE00707F, 0x0000503B, func(s *step) error { return s.putX(srlw(s.src1(), s.src2())) }},   // SRLW
	{0xFE00707F, 0x4000503B, func(s *step) error { return s.putX(sraw(s.src1(), s.src2())) }},   // SRAW

	{0x0000707F, 0x0000000F, fence},  // FENCE
	{0xFFFFFFFF, 0x00000073, ecall},  // ECALL
	{0xFFFFFFFF, 0x00100073, ebreak}, // EBREAK
}

func bit(ok bool) uint64 {
	if ok {
		return 1
	}
	return 0
}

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

func (c *CPU) addi(i instruction) {
	if rd := i.rd(); rd != 0 {
		c.X[rd] = c.X[i.rs1()] + i.immI()
	}
}

func lui(s *step) error   { return s.putX(s.i.immU()) }
func auipc(s *step) error { return s.putX(s.PC + s.i.immU()) }

func (s *step) branch(take bool) error {
	if take {
		s.next = s.PC + s.i.immB()
	}
	return nil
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

func (s *step) load(size int, signed bool) error {
	v, err := s.loadReg(size)
	if err != nil {
		return err
	}
	if signed {
		v = sext(v, size*8)
	}
	return s.putX(v)
}

// 整数和浮点加载共用 rs1 + 立即数的寻址方式。
func (s *step) loadReg(size int) (uint64, error) {
	addr := s.src1() + s.i.immI()
	if p, tag := s.lookup(addr, readPerm); p.tag == tag && addr&pageMask+uint64(size) <= pageSize {
		pa := p.page | addr&pageMask
		if v, ok := s.ram.ReadDirect(pa, size); ok {
			return v, nil
		}
		return s.ram.ReadMapped(pa, size), nil
	}
	return s.read(addr, size, readPerm)
}

// RAM 和 MMIO 都同步完成，取指会检查物理页版本，没有待提交的写缓冲。
func fence(s *step) error { return nil }
