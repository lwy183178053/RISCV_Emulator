package softfloat

import (
	"math"
	"math/bits"
)

func (f Format) zero(a uint64) bool      { return a&^f.Sign == 0 }
func (f Format) isInf(a uint64) bool     { return a&^f.Sign == f.inf }
func (f Format) isNaN(a uint64) bool     { return a&^f.Sign > f.inf }
func (f Format) signaling(a uint64) bool { return f.isNaN(a) && a&^f.Sign < f.NaN }
func (f Format) nanFlags(values ...uint64) uint64 {
	for _, v := range values {
		if f.signaling(v) {
			return NV
		}
	}
	return 0
}

func (f Format) number(a uint64) float64 {
	if f == Half {
		a, _ = Double.Convert(Half, a, RNE)
	}
	if f == Single {
		return float64(math.Float32frombits(uint32(a)))
	}
	return math.Float64frombits(a)
}

// 异号相消只在向负无穷舍入时产生负零。
func (f Format) zeroSign(a, b uint64, mode Mode) uint64 {
	if (a^b)&f.Sign == 0 {
		return a & f.Sign
	}
	if mode == RDN {
		return f.Sign
	}
	return 0
}

// 先对齐指数，再做一次带进位的加法或带借位的减法。只在 pack 中舍入。
func (f *Format) sum(x, y finite, mode Mode) (uint64, uint64) {
	if x.hi == 0 && y.hi == 0 {
		return f.zeroSign(x.sign, y.sign, mode), 0
	}
	if x.hi == 0 {
		return f.pack(y, mode)
	}
	if y.hi == 0 {
		return f.pack(x, mode)
	}
	// 让绝对值较大的数在前。异号相减时，结果沿用它的符号。
	if x.exp < y.exp || x.exp == y.exp && (x.hi < y.hi || x.hi == y.hi && x.lo < y.lo) {
		x, y = y, x
	}
	y = y.shiftRight(x.exp - y.exp)
	var carry uint64
	if x.sign == y.sign {
		x.lo, carry = bits.Add64(x.lo, y.lo, 0)
		x.hi, carry = bits.Add64(x.hi, y.hi, carry)
		if carry != 0 {
			x = x.shiftRight(1)
			x.hi |= 1 << 63
		}
	} else {
		x.lo, carry = bits.Sub64(x.lo, y.lo, 0)
		x.hi, _ = bits.Sub64(x.hi, y.hi, carry)
		if x.hi|x.lo == 0 {
			return f.zeroSign(x.sign, y.sign, mode), 0
		}
		x = x.normalize()
	}
	return f.pack(x, mode)
}

// 两个输入都来自 unpack，尾数各自只占高 64 位。
func product(x, y finite) finite {
	hi, lo := bits.Mul64(x.hi, y.hi)
	return finite{x.sign ^ y.sign, hi, lo, x.exp + y.exp + 1}.normalize()
}

func (f Format) Add(a, b uint64, mode Mode) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		return f.NaN, f.nanFlags(a, b)
	}
	if f.isInf(a) && f.isInf(b) && a != b {
		return f.NaN, NV
	}
	if f.isInf(a) {
		return a, 0
	}
	if f.isInf(b) {
		return b, 0
	}
	return f.sum(f.unpack(a), f.unpack(b), mode)
}

func (f Format) Sub(a, b uint64, mode Mode) (uint64, uint64) { return f.Add(a, b^f.Sign, mode) }

func (f Format) Mul(a, b uint64, mode Mode) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		return f.NaN, f.nanFlags(a, b)
	}
	sign := (a ^ b) & f.Sign
	if f.isInf(a) || f.isInf(b) {
		if f.zero(a) || f.zero(b) {
			return f.NaN, NV
		}
		return sign | f.inf, 0
	}
	return f.pack(product(f.unpack(a), f.unpack(b)), mode)
}
func (f Format) Div(a, b uint64, mode Mode) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		return f.NaN, f.nanFlags(a, b)
	}
	sign := (a ^ b) & f.Sign
	if f.isInf(a) && f.isInf(b) || f.zero(a) && f.zero(b) {
		return f.NaN, NV
	}
	if f.isInf(a) {
		return sign | f.inf, 0
	}
	if f.isInf(b) {
		return sign, 0
	}
	if f.zero(b) {
		return sign | f.inf, DZ
	}
	if f.zero(a) {
		return sign, 0
	}
	x, y := f.unpack(a), f.unpack(b)
	// 将两个尾数的商放在 64 位内，非零余数并入粘滞位。
	q, r := bits.Div64(x.hi>>1, x.hi<<63, y.hi)
	if r != 0 {
		q |= 1
	}
	return f.pack(finite{sign: sign, hi: q, exp: x.exp - y.exp}.normalize(), mode)
}

// FMA 先算精确的 a*b+c，中间乘积不舍入。
func (f Format) FMA(a, b, c uint64, mode Mode) (uint64, uint64) {
	if f.isInf(a) && f.zero(b) || f.isInf(b) && f.zero(a) {
		return f.NaN, NV
	}
	if f.isNaN(a) || f.isNaN(b) || f.isNaN(c) {
		return f.NaN, f.nanFlags(a, b, c)
	}
	sign := (a ^ b) & f.Sign
	if f.isInf(a) || f.isInf(b) {
		return f.Add(sign|f.inf, c, mode)
	}
	if f.isInf(c) {
		return c, 0
	}
	return f.sum(product(f.unpack(a), f.unpack(b)), f.unpack(c), mode)
}

func (f Format) Sqrt(a uint64, mode Mode) (uint64, uint64) {
	if f.isNaN(a) {
		return f.NaN, f.nanFlags(a)
	}
	if f.zero(a) || a == f.inf {
		return a, 0
	}
	if a&f.Sign != 0 {
		return f.NaN, NV
	}
	x := f.unpack(a)
	// 将指数调整为偶数，对 128 位被开方数做整数牛顿迭代。
	hi, lo := x.hi>>1, x.hi<<63
	if x.exp&1 != 0 {
		hi, lo = x.hi, 0
	}
	root := ^uint64(0)
	for {
		q, r := bits.Div64(hi, lo, root)
		if q >= root {
			if q != root || r != 0 {
				root |= 1
			}
			break
		}
		root -= (root - q + 1) / 2 // 向下取 (root+q)/2，避免相加溢出。
	}
	return f.pack(finite{hi: root, exp: x.exp >> 1}, mode)
}

func (f Format) Class(a uint64) uint64 {
	switch {
	case f.signaling(a):
		return 1 << 8
	case f.isNaN(a):
		return 1 << 9
	}
	index := uint(1) // 负正规数
	switch {
	case f.isInf(a):
		index = 0
	case f.zero(a):
		index = 3
	case a&^f.Sign < 1<<f.fraction:
		index = 2
	}
	if a&f.Sign == 0 {
		index = 7 - index
	}
	return 1 << index
}

func (f Format) MinMax(a, b uint64, maximum bool) (uint64, uint64) {
	flags := f.nanFlags(a, b)
	if f.isNaN(a) && f.isNaN(b) {
		return f.NaN, flags
	}
	if f.isNaN(a) {
		return b, flags
	}
	if f.isNaN(b) {
		return a, flags
	}
	if f.zero(a) && f.zero(b) {
		if maximum {
			return a & b, 0
		}
		return a | b, 0
	}
	if (f.number(a) < f.number(b)) != maximum {
		return a, 0
	}
	return b, 0
}

// Zfa 的 FMINM 和 FMAXM 在任一输入为 NaN 时传播规范 NaN。
func (f Format) MinMaxM(a, b uint64, maximum bool) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		return f.NaN, f.nanFlags(a, b)
	}
	return f.MinMax(a, b, maximum)
}

// funct3 的 0、1、2 分别对应 FLE、FLT、FEQ。4 和 5 是静默比较 FLEQ、FLTQ。
func (f Format) Compare(a, b uint64, funct3 uint32) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		if funct3 >= 2 {
			return 0, f.nanFlags(a, b)
		}
		return 0, NV
	}
	funct3 &= 3
	x, y := f.number(a), f.number(b)
	if funct3 == 0 && x <= y || funct3 == 1 && x < y || funct3 == 2 && x == y {
		return 1, 0
	}
	return 0, 0
}
