package softfloat

import "math"

// FLI 的 32 个立即数。索引 1、30、31 的位模式由目标格式决定。
var immediates = [32]float64{
	-1, 0, 0x1p-16, 0x1p-15, 0x1p-8, 0x1p-7, 0.0625, 0.125,
	0.25, 0.3125, 0.375, 0.4375, 0.5, 0.625, 0.75, 0.875,
	1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4,
	8, 16, 128, 256, 32768, 65536,
}

func (f Format) Immediate(index uint32) uint64 {
	switch index {
	case 1:
		return 1 << f.fraction
	case 30:
		return f.inf
	case 31:
		return f.NaN
	}
	bits := math.Float64bits(immediates[index])
	if f == Double {
		return bits
	}
	value, _ := f.Convert(Double, bits, RNE)
	return value
}

// FROUND 和 FROUNDNX 都要保留零的符号，只有后者报告不精确。
func (f Format) RoundIntegral(a uint64, mode Mode, exact bool) (uint64, uint64) {
	if f.isNaN(a) {
		return f.NaN, f.nanFlags(a)
	}
	// 指数不小于尾数位数时已没有小数位，也包含无穷大。
	if f.zero(a) || f.unpack(a).exp >= f.fraction {
		return a, 0
	}
	q, flags := f.ToInt(a, 64, false, mode)
	value, _ := f.FromInt(q, 64, false, mode)
	if !exact {
		flags = 0
	}
	return value | (a & f.Sign), flags
}

// FCVTMOD.W.D 的标志与向零舍入的 FCVT.W.D 相同，溢出时保留低 32 位。
func (f Format) ModWord(a uint64) (uint64, uint64) {
	if f.isNaN(a) || f.isInf(a) {
		return 0, NV
	}
	value, flags := f.ToInt(a, 32, false, RTZ)
	if flags&NV == 0 {
		return value, flags
	}
	x := f.unpack(a)
	if x.exp <= 63 {
		value = x.hi >> (63 - x.exp)
	} else {
		value = x.hi << (x.exp - 63)
	}
	if x.sign != 0 {
		value = -value
	}
	return value, flags
}

func (f Format) Convert(src Format, a uint64, mode Mode) (uint64, uint64) {
	if src.isNaN(a) {
		return f.NaN, src.nanFlags(a)
	}
	x := src.unpack(a)
	if x.sign != 0 {
		x.sign = f.Sign
	}
	if src.isInf(a) {
		return x.sign | f.inf, 0
	}
	return f.pack(x, mode)
}

func (f Format) FromInt(a uint64, width int, unsigned bool, mode Mode) (uint64, uint64) {
	if width < 64 {
		a <<= 64 - width
		if unsigned {
			a >>= 64 - width
		} else {
			a = uint64(int64(a) >> (64 - width))
		}
	}
	x := finite{hi: a, exp: 63}
	if !unsigned && int64(a) < 0 {
		x.sign = f.Sign
		x.hi = -a
	}
	return f.pack(x.normalize(), mode)
}

// 先按指定模式舍入，再检查是否超出目标整数范围。溢出只置 NV。
func (f Format) ToInt(a uint64, width int, unsigned bool, mode Mode) (uint64, uint64) {
	low, high := uint64(0), uint64(1)<<width-1
	if !unsigned {
		high >>= 1
		low = ^high // 用补码保存有符号下限，-low 是它的绝对值。
	}
	if f.isNaN(a) {
		return high, NV
	}
	x := f.unpack(a)
	// 无穷大的指数也超过 63，和超出 64 位的有限数一起处理。
	if x.exp <= 63 {
		// |x| 小于 1 时仍要保留它和 0.5 的大小关系。
		m := jam(x.hi, max(0, -x.exp))
		q, flags := roundedInt(m, 63-max(0, x.exp), x.sign != 0, mode)
		if x.sign != 0 && q <= -low {
			return -q, flags
		}
		if x.sign == 0 && q <= high {
			return q, flags
		}
	}
	if x.sign != 0 {
		return low, NV
	}
	return high, NV
}
