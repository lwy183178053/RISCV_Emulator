package softfloat

import (
	"math"
	"math/big"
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
	if f == Single {
		return float64(math.Float32frombits(uint32(a)))
	}
	return math.Float64frombits(a)
}
func (f Format) rat(a uint64) *big.Rat { return new(big.Rat).SetFloat64(f.number(a)) }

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
	return f.round(new(big.Rat).Add(f.rat(a), f.rat(b)), f.zeroSign(a, b, mode), mode)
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
	return f.round(new(big.Rat).Mul(f.rat(a), f.rat(b)), sign, mode)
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
	return f.round(new(big.Rat).Quo(f.rat(a), f.rat(b)), sign, mode)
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
	v := new(big.Rat).Mul(f.rat(a), f.rat(b))
	return f.round(v.Add(v, f.rat(c)), f.zeroSign(sign, c, mode), mode)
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

// funct3 的 0、1、2 分别对应 FLE、FLT、FEQ。
func (f Format) Compare(a, b uint64, funct3 uint32) (uint64, uint64) {
	if f.isNaN(a) || f.isNaN(b) {
		if funct3 == 2 {
			return 0, f.nanFlags(a, b)
		}
		return 0, NV
	}
	x, y := f.number(a), f.number(b)
	if funct3 == 0 && x <= y || funct3 == 1 && x < y || funct3 == 2 && x == y {
		return 1, 0
	}
	return 0, 0
}
