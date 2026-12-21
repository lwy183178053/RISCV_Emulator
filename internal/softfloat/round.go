// Package softfloat 用整数保存有限数的尾数与指数，只在写回目标格式时舍入。
// 输入输出都是 IEEE 754 原始位，NaN 装箱由 CPU 处理。
package softfloat

import (
	"cmp"
	"math/bits"
)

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
	Half   = Format{10, 15, 1 << 15, 0x7c00, 0x7e00}
	Single = Format{23, 127, 1 << 31, 0x7f800000, 0x7fc00000}
	Double = Format{52, 1023, 1 << 63, 0x7ff0000000000000, 0x7ff8000000000000}
)

// 有非零余数时，比较它与半个单位的大小，决定绝对值是否加一。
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

// finite 表示有限数，数值的绝对值为 (hi + lo/2^64) × 2^(exp-63)。
// 非零时 hi 的最高位为 1。两个双精度数相乘只需 106 位，乘积的低位可以一直保留到加法完成。
type finite struct {
	sign   uint64
	hi, lo uint64
	exp    int
}

func (f *Format) unpack(a uint64) finite {
	exp := int((a &^ f.Sign) >> f.fraction)
	mask := uint64(1)<<f.fraction - 1
	x := finite{sign: a & f.Sign, hi: (a & mask) << (63 - f.fraction), exp: exp - f.bias}
	if exp == 0 { // 次正规数没有隐含的 1，指数从 1-bias 开始。
		x.exp++
		return x.normalize()
	}
	x.hi |= 1 << 63
	return x
}

func (x finite) normalize() finite {
	if x.hi == 0 {
		if x.lo == 0 {
			return finite{sign: x.sign}
		}
		x.hi, x.lo = x.lo, 0
		x.exp -= 64
	}
	n := bits.LeadingZeros64(x.hi)
	x.hi = x.hi<<n | x.lo>>(64-n)
	x.lo <<= n
	x.exp -= n
	return x
}

// 右移并保留粘滞位。移出的位只要有一个 1，就将结果最低位置 1。
func jam(v uint64, n int) uint64 {
	q := v >> n
	if q<<n != v {
		q |= 1
	}
	return q
}

func (x finite) significand() uint64 {
	if x.lo != 0 {
		return x.hi | 1
	}
	return x.hi
}

func (x finite) shiftRight(n int) finite {
	if n >= 64 {
		x.lo = jam(x.significand(), n-64)
		x.hi = 0
	} else {
		x.lo = x.hi<<(64-n) | jam(x.lo, n)
		x.hi >>= n
	}
	x.exp += n
	return x
}

// 舍去低 n 位。余数恰好等于半个单位时，RNE 看保留部分的奇偶，RMM 远离零。
func roundedInt(m uint64, n int, negative bool, mode Mode) (uint64, uint64) {
	q := m >> n
	rest := m - (q << n)
	if rest == 0 {
		return q, 0
	}
	half := uint64(1) << (n - 1)
	if up(mode, negative, q&1 != 0, cmp.Compare(rest, half)) {
		q++
	}
	return q, NX
}

func (f *Format) pack(x finite, mode Mode) (uint64, uint64) {
	if x.hi == 0 {
		return x.sign, 0
	}
	minExp := 1 - f.bias
	hidden := uint64(1) << f.fraction
	m := x.significand()
	q, flags := roundedInt(m, 63-f.fraction, x.sign != 0, mode)
	if x.exp < minExp {
		// 次正规数按最小指数对齐后再舍入。UF 判断用的是未限制指数范围的舍入结果。
		tiny := x.exp < minExp-1 || q < 2*hidden
		q, flags = roundedInt(jam(m, minExp-x.exp), 63-f.fraction, x.sign != 0, mode)
		if tiny && flags != 0 {
			flags |= UF
		}
		return x.sign | q, flags
	}
	if q == 2*hidden {
		q = hidden
		x.exp++
	}
	if x.exp > f.bias {
		if mode == RTZ || mode == RUP && x.sign != 0 || mode == RDN && x.sign == 0 {
			return x.sign | (f.inf - 1), OF | NX
		}
		return x.sign | f.inf, OF | NX
	}
	return x.sign | uint64(x.exp+f.bias)<<f.fraction | (q - hidden), flags
}
