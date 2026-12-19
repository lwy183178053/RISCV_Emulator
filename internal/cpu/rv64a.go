package cpu

// 各 hart 轮流执行，共享内存。一次 Step 完成整条 AMO，期间不会切换 hart。
var atomicOps = []operation{
	{0xF9F0707F, 0x1000202F, lr(4)},          // LR.W
	{0xF800707F, 0x1800202F, sc(4)},          // SC.W
	{0xF800707F, 0x0800202F, amo(4, swapOp)}, // AMOSWAP.W
	{0xF800707F, 0x0000202F, amo(4, add)},    // AMOADD.W
	{0xF800707F, 0x2000202F, amo(4, xor)},    // AMOXOR.W
	{0xF800707F, 0x6000202F, amo(4, and)},    // AMOAND.W
	{0xF800707F, 0x4000202F, amo(4, or)},     // AMOOR.W
	{0xF800707F, 0x8000202F, amo(4, minOp)},  // AMOMIN.W
	{0xF800707F, 0xA000202F, amo(4, maxOp)},  // AMOMAX.W
	{0xF800707F, 0xC000202F, amo(4, minuOp)}, // AMOMINU.W
	{0xF800707F, 0xE000202F, amo(4, maxuOp)}, // AMOMAXU.W
	{0xF9F0707F, 0x1000302F, lr(8)},          // LR.D
	{0xF800707F, 0x1800302F, sc(8)},          // SC.D
	{0xF800707F, 0x0800302F, amo(8, swapOp)}, // AMOSWAP.D
	{0xF800707F, 0x0000302F, amo(8, add)},    // AMOADD.D
	{0xF800707F, 0x2000302F, amo(8, xor)},    // AMOXOR.D
	{0xF800707F, 0x6000302F, amo(8, and)},    // AMOAND.D
	{0xF800707F, 0x4000302F, amo(8, or)},     // AMOOR.D
	{0xF800707F, 0x8000302F, amo(8, minOp)},  // AMOMIN.D
	{0xF800707F, 0xA000302F, amo(8, maxOp)},  // AMOMAX.D
	{0xF800707F, 0xC000302F, amo(8, minuOp)}, // AMOMINU.D
	{0xF800707F, 0xE000302F, amo(8, maxuOp)}, // AMOMAXU.D
}

// 当前保留集覆盖整块 RAM。包括外部 RAM.Write 在内的任意写入都让保留失效。
type reservation struct {
	addr    uint64
	size    int
	version uint64
}

func (s *step) atomicAddress(size int, perm byte) (uint64, error) {
	addr := s.src1()
	if addr%uint64(size) != 0 {
		return 0, fault(accessCode(perm)-1, addr, "原子指令地址未对齐")
	}
	pa, err := s.resolve(addr, size, perm)
	if err != nil {
		return 0, err
	}
	if !s.bus.IsRAM(pa, size) {
		return 0, fault(accessCode(perm), addr, "原子操作需要 RAM")
	}
	return pa, nil
}

func lr(size int) handler {
	return func(s *step) error {
		addr, err := s.atomicAddress(size, readPerm)
		if err != nil {
			return err
		}
		v, err := s.bus.Read(addr, size)
		if err != nil {
			return fault(5, s.src1(), err.Error())
		}
		s.reservation = reservation{addr, size, s.bus.WriteVersion()}
		return s.putX(sext(v, size*8))
	}
}

func sc(size int) handler {
	return func(s *step) error {
		addr, err := s.atomicAddress(size, writePerm)
		if err != nil {
			return err
		}
		ok := s.reservation == (reservation{addr, size, s.bus.WriteVersion()})
		s.reservation = reservation{}
		if !ok {
			return s.putX(1)
		}
		if err := s.bus.Write(addr, size, s.src2()); err != nil {
			return fault(7, s.src1(), err.Error())
		}
		return s.putX(0)
	}
}

func amo(size int, fn binaryOp) handler {
	return func(s *step) error {
		addr, err := s.atomicAddress(size, readPerm|writePerm)
		if err != nil {
			return err
		}
		old, err := s.bus.Read(addr, size)
		if err != nil {
			return fault(7, s.src1(), err.Error())
		}
		old = sext(old, size*8)
		b := sext(s.src2(), size*8)
		if err := s.bus.Write(addr, size, fn(old, b)); err != nil {
			return fault(7, s.src1(), err.Error())
		}
		return s.putX(old)
	}
}

func swapOp(a, b uint64) uint64 { return b }
func minOp(a, b uint64) uint64  { return uint64(min(int64(a), int64(b))) }
func maxOp(a, b uint64) uint64  { return uint64(max(int64(a), int64(b))) }
func minuOp(a, b uint64) uint64 { return min(a, b) }
func maxuOp(a, b uint64) uint64 { return max(a, b) }
