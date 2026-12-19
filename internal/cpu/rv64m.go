package cpu

import "math/bits"

var mulOps = []operation{
	{0xFE00707F, 0x02000033, register(mul)},    // MUL
	{0xFE00707F, 0x02001033, register(mulh)},   // MULH
	{0xFE00707F, 0x02002033, register(mulhsu)}, // MULHSU
	{0xFE00707F, 0x02003033, register(mulhu)},  // MULHU
	{0xFE00707F, 0x02004033, register(div)},    // DIV
	{0xFE00707F, 0x02005033, register(divu)},   // DIVU
	{0xFE00707F, 0x02006033, register(rem)},    // REM
	{0xFE00707F, 0x02007033, register(remu)},   // REMU
	{0xFE00707F, 0x0200003B, register(mulw)},   // MULW
	{0xFE00707F, 0x0200403B, register(divw)},   // DIVW
	{0xFE00707F, 0x0200503B, register(divuw)},  // DIVUW
	{0xFE00707F, 0x0200603B, register(remw)},   // REMW
	{0xFE00707F, 0x0200703B, register(remuw)},  // REMUW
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
