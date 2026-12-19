package softfloat

import "math/big"

func (f Format) Convert(src Format, a uint64, mode Mode) (uint64, uint64) {
	if src.isNaN(a) {
		return f.NaN, src.nanFlags(a)
	}
	sign := uint64(0)
	if a&src.Sign != 0 {
		sign = f.Sign
	}
	if src.isInf(a) {
		return sign | f.inf, 0
	}
	return f.round(src.rat(a), sign, mode)
}

func (f Format) FromInt(a uint64, width int, unsigned bool, mode Mode) (uint64, uint64) {
	if width == 32 {
		if unsigned {
			a = uint64(uint32(a))
		} else {
			a = uint64(int32(a))
		}
	}
	v := new(big.Rat)
	if unsigned {
		v.SetUint64(a)
	} else {
		v.SetInt64(int64(a))
	}
	return f.round(v, 0, mode)
}

// 先按指定模式舍入，再检查是否超出目标整数范围。溢出只置 NV。
func (f Format) ToInt(a uint64, width int, unsigned bool, mode Mode) (uint64, uint64) {
	low, high := new(big.Int), new(big.Int)
	if unsigned {
		high.Lsh(big.NewInt(1), uint(width))
	} else {
		high.Lsh(big.NewInt(1), uint(width-1))
		low.Neg(high)
	}
	high.Sub(high, big.NewInt(1))
	if f.isNaN(a) || a == f.inf {
		return high.Uint64(), NV
	}
	if f.isInf(a) {
		return uint64(low.Int64()), NV
	}
	n, flags := roundedInt(f.rat(a), 0, mode)
	if a&f.Sign != 0 {
		n.Neg(n)
	}
	if n.Cmp(low) < 0 {
		return uint64(low.Int64()), NV
	}
	if n.Cmp(high) > 0 {
		return high.Uint64(), NV
	}
	if unsigned {
		return n.Uint64(), flags
	}
	return uint64(n.Int64()), flags
}
