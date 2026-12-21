package cpu

import "math/bits"

// B = Zba（地址计算）、Zbb（基本位操作）、Zbs（单比特操作）。
// .uw 只零扩展第一个操作数，.w 则把最终的 32 位结果符号扩展。
var bitOps = []operation{
	{0xfe00707f, 0x0800003b, shiftAdd}, // add.uw
	{0xfe007077, 0x20002033, shiftAdd}, // sh1add[.uw]
	{0xfe007077, 0x20004033, shiftAdd},
	{0xfe007077, 0x20006033, shiftAdd},
	{0xfc00707f, 0x0800101b, func(s *step) error { return s.putX(uint64(uint32(s.src1())) << (s.i >> 20 & 63)) }},
	{0xfe00707f, 0x40007033, func(s *step) error { return s.putX(s.src1() &^ s.src2()) }},   // andn
	{0xfe00707f, 0x40006033, func(s *step) error { return s.putX(s.src1() | ^s.src2()) }},   // orn
	{0xfe00707f, 0x40004033, func(s *step) error { return s.putX(^(s.src1() ^ s.src2())) }}, // xnor
	{0xfff0707f, 0x60001013, func(s *step) error { return s.putX(uint64(bits.LeadingZeros64(s.src1()))) }},
	{0xfff0707f, 0x60101013, func(s *step) error { return s.putX(uint64(bits.TrailingZeros64(s.src1()))) }},
	{0xfff0707f, 0x60201013, func(s *step) error { return s.putX(uint64(bits.OnesCount64(s.src1()))) }},
	{0xfff0707f, 0x6000101b, func(s *step) error { return s.putX(uint64(bits.LeadingZeros32(uint32(s.src1())))) }},
	{0xfff0707f, 0x6010101b, func(s *step) error { return s.putX(uint64(bits.TrailingZeros32(uint32(s.src1())))) }},
	{0xfff0707f, 0x6020101b, func(s *step) error { return s.putX(uint64(bits.OnesCount32(uint32(s.src1())))) }},
	{0xfe00707f, 0x0a004033, func(s *step) error { return s.putX(minOp(s.src1(), s.src2())) }},
	{0xfe00707f, 0x0a005033, func(s *step) error { return s.putX(min(s.src1(), s.src2())) }},
	{0xfe00707f, 0x0a006033, func(s *step) error { return s.putX(maxOp(s.src1(), s.src2())) }},
	{0xfe00707f, 0x0a007033, func(s *step) error { return s.putX(max(s.src1(), s.src2())) }},
	{0xfff0707f, 0x60401013, func(s *step) error { return s.putX(sext(s.src1(), 8)) }},
	{0xfff0707f, 0x60501013, func(s *step) error { return s.putX(sext(s.src1(), 16)) }},
	{0xfff0707f, 0x0800403b, func(s *step) error { return s.putX(s.src1() & 65535) }},
	{0xfe003077, 0x60001033, rotate}, // rol、ror 及对应 W 指令
	{0xfc00707f, 0x60005013, rotate},
	{0xfe00707f, 0x6000501b, rotate},
	{0xfff0707f, 0x28705013, orcBytes},
	{0xfff0707f, 0x6b805013, func(s *step) error { return s.putX(bits.ReverseBytes64(s.src1())) }},
	{0xfe00707f, 0x48001033, oneBit}, // bclr
	{0xfe00707f, 0x48005033, oneBit}, // bext
	{0xfe00707f, 0x68001033, oneBit}, // binv
	{0xfe00707f, 0x28001033, oneBit}, // bset
	{0xfc00707f, 0x48001013, oneBit},
	{0xfc00707f, 0x48005013, oneBit},
	{0xfc00707f, 0x68001013, oneBit},
	{0xfc00707f, 0x28001013, oneBit},
	// Zicond
	{0xfe00707f, 0x0e005033, func(s *step) error { return s.putX(s.src1() * bit(s.src2() != 0)) }},
	{0xfe00707f, 0x0e007033, func(s *step) error { return s.putX(s.src1() * bit(s.src2() == 0)) }},
}

func shiftAdd(s *step) error {
	x := s.src1()
	if s.i&8 != 0 {
		x = uint64(uint32(x))
	}
	return s.putX((x << (s.i.funct3() / 2)) + s.src2())
}

func rotate(s *step) error {
	amount := int(s.src2())
	if s.i&32 == 0 {
		amount = int(s.i >> 20 & 63)
	}
	if s.i.funct3() == 5 {
		amount = -amount
	}
	if s.i&8 != 0 {
		return s.putX(word(uint64(bits.RotateLeft32(uint32(s.src1()), amount))))
	}
	return s.putX(bits.RotateLeft64(s.src1(), amount))
}

func oneBit(s *step) error {
	n := s.src2() & 63
	if s.i&32 == 0 {
		n = uint64(s.i >> 20 & 63)
	}
	if s.i.funct3() == 5 {
		return s.putX(s.src1() >> n & 1)
	}
	mask := uint64(1) << n
	switch s.i >> 29 {
	case 1:
		return s.putX(s.src1() | mask)
	case 2:
		return s.putX(s.src1() &^ mask)
	default:
		return s.putX(s.src1() ^ mask)
	}
}

func orcBytes(s *step) error {
	var v uint64
	for n := 0; n < 64; n += 8 {
		if s.src1()>>n&255 != 0 {
			v |= 255 << n
		}
	}
	return s.putX(v)
}
