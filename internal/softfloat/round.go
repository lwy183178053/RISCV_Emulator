// Package softfloat 用精确分数保存有限数，只在写回目标格式时舍入。
// 输入输出都是 IEEE 754 原始位，NaN 装箱由 CPU 处理。
package softfloat

import "math/big"

type Mode uint32

const (
	RNE Mode = iota // 最近，平分取偶
	RTZ             // 向零
	RDN             // 向负无穷
	RUP             // 向正无穷
	RMM             // 最近，平分时取绝对值较大者
)
const (
	NX uint64 = 1 << iota // 不精确
	UF                    // 下溢
	OF                    // 上溢
	DZ                    // 除零
	NV                    // 无效操作
)

type Format struct {
	fraction int
	bias     int
	Sign     uint64
	inf      uint64
	NaN      uint64
}

var (
	Single = Format{23, 127, 1 << 31, 0x7f800000, 0x7fc00000}
	Double = Format{52, 1023, 1 << 63, 0x7ff0000000000000, 0x7ff8000000000000}
)

// 将 |v| 乘以 2^shift，仍保留整数分子和分母。
func scaled(v *big.Rat, shift int) (*big.Int, *big.Int) {
	n := new(big.Int).Abs(v.Num())
	d := new(big.Int).Set(v.Denom())
	if shift >= 0 {
		n.Lsh(n, uint(shift))
	} else {
		d.Lsh(d, uint(-shift))
	}
	return n, d
}

// 返回非零有限数绝对值的二进制指数，向下取整。
func exponent(v *big.Rat) int {
	e := v.Num().BitLen() - v.Denom().BitLen()
	n, d := scaled(v, -e)
	if n.Cmp(d) < 0 {
		e--
	}
	return e
}

// 已有非零余数时，比较它与半个单位的大小，决定绝对值是否加一。
func up(mode Mode, negative, odd bool, half int) bool {
	switch mode {
	case RNE:
		return half > 0 || half == 0 && odd
	case RDN:
		return negative
	case RUP:
		return !negative
	case RMM:
		return half >= 0
	}
	return false
}

func roundedInt(v *big.Rat, shift int, mode Mode) (*big.Int, uint64) {
	n, d := scaled(v, shift)
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(n, d, r)
	if r.Sign() == 0 {
		return q, 0
	}
	half := r.Lsh(r, 1).Cmp(d)
	if up(mode, v.Sign() < 0, q.Bit(0) != 0, half) {
		q.Add(q, big.NewInt(1))
	}
	return q, NX
}

func (f Format) round(v *big.Rat, zeroSign uint64, mode Mode) (uint64, uint64) {
	if v.Sign() == 0 {
		return zeroSign, 0
	}
	sign := uint64(0)
	if v.Sign() < 0 {
		sign = f.Sign
	}
	e := exponent(v)
	minExp := 1 - f.bias
	// 次正规数的最低位权重固定为 2^(minExp-fraction)。
	q, flags := roundedInt(v, f.fraction-max(e, minExp), mode)
	mant := q.Uint64()
	hidden := uint64(1) << f.fraction
	if e < minExp {
		if flags != 0 {
			// 将指数范围暂时视为无限，用目标精度判断舍入后是否仍然微小。
			normal, _ := roundedInt(v, f.fraction-e, mode)
			if e < minExp-1 || normal.Uint64() < 2*hidden {
				flags |= UF
			}
		}
		return sign | mant, flags
	}
	if mant == 2*hidden {
		mant = hidden
		e++
	}
	if e > f.bias {
		if mode == RTZ || mode == RUP && sign != 0 || mode == RDN && sign == 0 {
			return sign | (f.inf - 1), OF | NX
		}
		return sign | f.inf, OF | NX
	}
	return sign | uint64(e+f.bias)<<f.fraction | (mant - hidden), flags
}

// 平方根可能是无理数。整数平方根给出下界，再用平方比较半单位分界点。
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
	v := f.rat(a)
	e := exponent(v) >> 1
	n, d := scaled(v, 2*(f.fraction-e))
	q := new(big.Int).Quo(n, d)
	q.Sqrt(q)
	square := new(big.Int).Mul(q, q)
	flags := uint64(0)
	if square.Mul(square, d).Cmp(n) != 0 {
		flags = NX
		mid := new(big.Int).Lsh(q, 1)
		mid.Add(mid, big.NewInt(1))
		mid.Mul(mid, mid).Mul(mid, d)
		half := n.Lsh(n, 2).Cmp(mid)
		if up(mode, false, q.Bit(0) != 0, half) {
			q.Add(q, big.NewInt(1))
		}
	}
	// 非零有限浮点数的平方根一定是正规数。加法允许尾数进位。
	return uint64(e+f.bias-1)<<f.fraction + q.Uint64(), flags
}
