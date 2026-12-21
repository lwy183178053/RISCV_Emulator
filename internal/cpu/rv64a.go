package cpu

// aq/rl 组合共用同一处理函数。RAM 操作同步完成，不会跨指令重排。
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

// hart 记住最后一次 LR 的精确地址和宽度，RAM 负责监视所在的 64 字节区域。
type reservation struct {
	addr uint64
	size int
}

func (s *step) atomicAddress(size int, perm byte) (uint64, error) {
	addr := s.dataAddress(s.src1())
	if s.watch&perm != 0 && s.breakpoint(addr, perm) {
		return 0, fault(3, addr, "原子访存断点")
	}
	if addr%uint64(size) != 0 {
		// 普通访存支持非对齐；原子操作不能拆分，按特权规范 1.11 报访问错误。
		return 0, fault(accessCode(perm), addr, "原子指令地址未对齐")
	}
	pa, err := s.resolve(addr, size, perm)
	if err != nil {
		return 0, err
	}
	if !s.ram.IsRAM(pa, size) {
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
		v := s.ram.LoadReserved(s.HartID, addr, size)
		s.reservation = reservation{addr, size}
		return s.putX(sext(v, size*8))
	}
}

func sc(size int) handler {
	return func(s *step) error {
		last := s.reservation
		s.reservation = reservation{} // 无论 SC 成功与否，都不能再次利用这次 LR。
		addr, err := s.atomicAddress(size, writePerm)
		if err != nil {
			return err
		}
		if last != (reservation{addr, size}) || !s.ram.StoreConditional(s.HartID, addr, size, s.src2()) {
			return s.putX(1)
		}
		return s.putX(0)
	}
}

func amo(size int, fn func(uint64, uint64) uint64) handler {
	return func(s *step) error {
		addr, err := s.atomicAddress(size, readPerm|writePerm)
		if err != nil {
			return err
		}
		b := sext(s.src2(), size*8)
		old, _ := s.ram.Atomic(addr, size, func(v uint64) (uint64, bool) {
			return fn(sext(v, size*8), b), true
		})
		return s.putX(sext(old, size*8))
	}
}

func add(a, b uint64) uint64    { return a + b }
func xor(a, b uint64) uint64    { return a ^ b }
func or(a, b uint64) uint64     { return a | b }
func and(a, b uint64) uint64    { return a & b }
func swapOp(a, b uint64) uint64 { return b }
func minOp(a, b uint64) uint64  { return uint64(min(int64(a), int64(b))) }
func maxOp(a, b uint64) uint64  { return uint64(max(int64(a), int64(b))) }
func minuOp(a, b uint64) uint64 { return min(a, b) }
func maxuOp(a, b uint64) uint64 { return max(a, b) }
