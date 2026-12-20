package cpu

import "math/bits"

var mulOps = []operation{
	{0xFE00707F, 0x02000033, func(s *step) error { return s.putX(mul(s.src1(), s.src2())) }},    // MUL
	{0xFE00707F, 0x02001033, func(s *step) error { return s.putX(mulh(s.src1(), s.src2())) }},   // MULH
	{0xFE00707F, 0x02002033, func(s *step) error { return s.putX(mulhsu(s.src1(), s.src2())) }}, // MULHSU
	{0xFE00707F, 0x02003033, func(s *step) error { return s.putX(mulhu(s.src1(), s.src2())) }},  // MULHU
	{0xFE00707F, 0x02004033, func(s *step) error { return s.putX(div(s.src1(), s.src2())) }},    // DIV
	{0xFE00707F, 0x02005033, func(s *step) error { return s.putX(divu(s.src1(), s.src2())) }},   // DIVU
	{0xFE00707F, 0x02006033, func(s *step) error { return s.putX(rem(s.src1(), s.src2())) }},    // REM
	{0xFE00707F, 0x02007033, func(s *step) error { return s.putX(remu(s.src1(), s.src2())) }},   // REMU
	{0xFE00707F, 0x0200003B, func(s *step) error { return s.putX(mulw(s.src1(), s.src2())) }},   // MULW
	{0xFE00707F, 0x0200403B, func(s *step) error { return s.putX(divw(s.src1(), s.src2())) }},   // DIVW
	{0xFE00707F, 0x0200503B, func(s *step) error { return s.putX(divuw(s.src1(), s.src2())) }},  // DIVUW
	{0xFE00707F, 0x0200603B, func(s *step) error { return s.putX(remw(s.src1(), s.src2())) }},   // REMW
	{0xFE00707F, 0x0200703B, func(s *step) error { return s.putX(remuw(s.src1(), s.src2())) }},  // REMUW
}

func mul(a, b uint64) uint64   { return a * b }
func mulhu(a, b uint64) uint64 { hi, _ := bits.Mul64(a, b); return hi }

// 最高位为 1 的有符号数等于其无符号值减 2^64。
// 所以 a 为负时，乘积的高半部分需要减去 b。
func mulhsu(a, b uint64) uint64 {
	hi := mulhu(a, b)
	if int64(a) < 0 {
		hi -= b
	}
	return hi
}
func mulh(a, b uint64) uint64 {
	hi := mulhsu(a, b)
	if int64(b) < 0 {
		hi -= a
	}
	return hi
}

// 除零时商为全 1，余数为被除数。Go 的最小负数除以 -1 与 RISC-V 一致。
func div(a, b uint64) uint64 {
	if b == 0 {
		return ^uint64(0)
	}
	return uint64(int64(a) / int64(b))
}
func divu(a, b uint64) uint64 {
	if b == 0 {
		return ^uint64(0)
	}
	return a / b
}
func rem(a, b uint64) uint64 {
	if b == 0 {
		return a
	}
	return uint64(int64(a) % int64(b))
}
func remu(a, b uint64) uint64 {
	if b == 0 {
		return a
	}
	return a % b
}
func mulw(a, b uint64) uint64  { return word(a * b) }
func divw(a, b uint64) uint64  { return word(div(word(a), word(b))) }
func remw(a, b uint64) uint64  { return word(rem(word(a), word(b))) }
func divuw(a, b uint64) uint64 { return word(divu(a&0xffffffff, b&0xffffffff)) }
func remuw(a, b uint64) uint64 { return word(remu(a&0xffffffff, b&0xffffffff)) }
