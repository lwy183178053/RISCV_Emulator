package cpu

import (
	sf "github.com/lwy183178053/RISCV_Emulator/internal/softfloat"
	"math/bits"
)

func vectorFormat(w int) *sf.Format {
	switch w {
	case 16:
		return &sf.Half
	case 32:
		return single
	default:
		return double
	}
}
func (v *vOp) fp() fpStep { return fpStep{v.step, vectorFormat(v.w)} }

func (v *vOp) fpFlags(flags uint64) {
	if flags != 0 {
		v.CSR[fcsr] |= flags
		v.dirtyFloat()
	}
}

func (v *vOp) floating() error {
	rm := sf.Mode(v.CSR[fcsr] >> 5 & 7)
	if !v.floatEnabled() || rm > sf.RMM {
		return v.illegal()
	}
	if v.form == 1 && v.fn == 0x12 {
		return v.convertFloat(rm)
	}
	if v.w < 32 {
		return v.illegal()
	}
	fn := v.fn
	w, dw, aw, bw := v.w, v.w, v.w, 0
	var scalar uint64
	if v.form == 1 {
		bw = w
		switch fn {
		case 1, 3, 5, 7, 0x31, 0x33:
			return v.reduceFloat(rm)
		case 0x13:
			switch v.b {
			case 0, 4, 5, 16:
				bw = 0
			default:
				return v.illegal()
			}
		case 0x1d, 0x1f, 0x21, 0x27:
			return v.illegal()
		}
	} else {
		scalar = v.fp().readF(uint32(v.b))
		switch fn {
		case 0x0e, 0x0f:
			return v.slide(scalar, true)
		case 0x17:
			return v.merge(scalar)
		case 0x13:
			return v.illegal()
		}
	}
	switch fn {
	case 0x10:
		return v.scalarMove()
	case 0x18, 0x19, 0x1b, 0x1c, 0x1d, 0x1f:
		dw = 1
	case 0x30, 0x32, 0x34, 0x36, 0x38, 0x3c, 0x3d, 0x3e, 0x3f:
		dw = w * 2
		if fn == 0x34 || fn == 0x36 {
			aw = dw
		}
	case 0, 2, 4, 6, 8, 9, 10, 0x13, 0x20, 0x21, 0x24, 0x27, 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f:
	default:
		return v.illegal()
	}
	if !v.legal(dw, aw, bw) {
		return v.illegal()
	}
	f := vectorFormat(max(w, dw))
	var flags uint64
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		a, b := v.vget(v.a, i, aw), scalar
		if bw != 0 {
			b = v.vget(v.b, i, bw)
		}
		var value, exc uint64
		if dw > w {
			if aw == w {
				a, exc = f.Convert(*single, a, rm)
				flags |= exc
			}
			b, exc = f.Convert(*single, b, rm)
			flags |= exc
		}
		switch fn {
		case 0, 0x30, 0x34:
			value, exc = f.Add(a, b, rm)
		case 2, 0x32, 0x36:
			value, exc = f.Sub(a, b, rm)
		case 4, 6:
			value, exc = f.MinMax(a, b, fn == 6)
		case 8:
			value = a&^f.Sign | b&f.Sign
		case 9:
			value = a&^f.Sign | (^b)&f.Sign
		case 10:
			value = a ^ (b & f.Sign)
		case 0x13:
			switch v.b {
			case 0:
				value, exc = f.Sqrt(a, rm)
			case 4, 5:
				value, exc = estimate(f, a, rm, v.b == 4)
			case 16:
				value = f.Class(a)
			}
		case 0x18, 0x1c:
			value, exc = f.Compare(a, b, 2)
			if fn == 0x1c {
				value ^= 1
			}
		case 0x19:
			value, exc = f.Compare(a, b, 0)
		case 0x1b:
			value, exc = f.Compare(a, b, 1)
		case 0x1d:
			value, exc = f.Compare(b, a, 1)
		case 0x1f:
			value, exc = f.Compare(b, a, 0)
		case 0x20:
			value, exc = f.Div(a, b, rm)
		case 0x21:
			value, exc = f.Div(b, a, rm)
		case 0x24, 0x38:
			value, exc = f.Mul(a, b, rm)
		case 0x27:
			value, exc = f.Sub(b, a, rm)
		default:
			// 融合乘加只舍入一次。低两位依次表示 +ab+c、-ab-c、+ab-c、-ab+c。
			d := v.vget(v.d, i, dw)
			if fn&4 == 0 {
				a, d = d, a
			}
			if fn&1 != 0 {
				a ^= f.Sign
			}
			if fn&3 == 1 || fn&3 == 2 {
				d ^= f.Sign
			}
			value, exc = f.FMA(a, b, d, rm)
		}
		flags |= exc
		v.vput(v.d, i, dw, value)
	}
	v.fpFlags(flags)
	return nil
}

// 浮点归约统一按元素顺序求值，顺序加法是 V 规范允许的无序归约实现。
func (v *vOp) reduceFloat(rm sf.Mode) error {
	dw := v.w
	if v.fn >= 0x30 {
		dw *= 2
	}
	if !v.reductionOK(dw) {
		return v.illegal()
	}
	f := vectorFormat(dw)
	value := v.vget(v.b, 0, dw)
	var flags, exc uint64
	for i := 0; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		a := v.vget(v.a, i, v.w)
		if dw > v.w {
			a, exc = f.Convert(*single, a, rm)
			flags |= exc
		}
		if v.fn == 5 || v.fn == 7 {
			value, exc = f.MinMax(value, a, v.fn == 7)
		} else {
			value, exc = f.Add(value, a, rm)
		}
		flags |= exc
	}
	if v.n > 0 {
		v.vput(v.d, 0, dw, value)
	}
	v.fpFlags(flags)
	return nil
}

func (v *vOp) convertFloat(rm sf.Mode) error {
	aw, dw := v.w, v.w
	switch v.b {
	case 0, 1, 2, 3, 6, 7:
	case 8, 9, 10, 11, 12, 14, 15:
		dw *= 2
	case 16, 17, 18, 19, 20, 21, 22, 23:
		aw *= 2
	default:
		return v.illegal()
	}
	// 16 位整数与单精度可以互转。Zvfhmin 只增加 binary16 和 binary32 间的普通转换。
	if v.w < 32 && !(v.w == 16 && (v.b == 10 || v.b == 11 || v.b == 12 || v.b == 16 || v.b == 17 || v.b == 20 || v.b == 22 || v.b == 23)) {
		return v.illegal()
	}
	if !v.legal(dw, aw, 0) {
		return v.illegal()
	}
	src, dst := vectorFormat(aw), vectorFormat(dw)
	var flags uint64
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		a := v.vget(v.a, i, aw)
		var value, exc uint64
		switch v.b & 7 {
		case 0, 1:
			value, exc = src.ToInt(a, dw, v.b&1 == 0, rm)
		case 2, 3:
			value, exc = dst.FromInt(a, aw, v.b&1 == 0, rm)
		case 4:
			value, exc = dst.Convert(*src, a, rm)
		case 5: // 先向零截断，再将所有不精确结果的最低位置 1。
			value, exc = dst.Convert(*src, a, sf.RTZ)
			value |= exc & sf.NX
		case 6, 7:
			value, exc = src.ToInt(a, dw, v.b&1 == 0, sf.RTZ)
		}
		flags |= exc
		v.vput(v.d, i, dw, value)
	}
	v.fpFlags(flags)
	return nil
}

// V 1.0 的 VFREC7 和 VFRSQRT7 表。每个区间取中点倒数或中点的平方根倒数，舍入到七位。
var reciprocal7 = [128]uint8{
	127, 125, 123, 121, 119, 117, 116, 114, 112, 110, 109, 107, 105, 104, 102, 100,
	99, 97, 96, 94, 93, 91, 90, 88, 87, 85, 84, 83, 81, 80, 79, 77,
	76, 75, 74, 72, 71, 70, 69, 68, 66, 65, 64, 63, 62, 61, 60, 59,
	58, 57, 56, 55, 54, 53, 52, 51, 50, 49, 48, 47, 46, 45, 44, 43,
	42, 41, 40, 40, 39, 38, 37, 36, 35, 35, 34, 33, 32, 31, 31, 30,
	29, 28, 28, 27, 26, 25, 25, 24, 23, 23, 22, 21, 21, 20, 19, 19,
	18, 17, 17, 16, 15, 15, 14, 14, 13, 12, 12, 11, 11, 10, 9, 9,
	8, 8, 7, 7, 6, 5, 5, 4, 4, 3, 3, 2, 2, 1, 1, 0,
}
var reciprocalSqrt7 = [128]uint8{
	52, 51, 50, 48, 47, 46, 44, 43, 42, 41, 40, 39, 38, 36, 35, 34,
	33, 32, 31, 30, 30, 29, 28, 27, 26, 25, 24, 23, 23, 22, 21, 20,
	19, 19, 18, 17, 16, 16, 15, 14, 14, 13, 12, 12, 11, 10, 10, 9,
	9, 8, 7, 7, 6, 6, 5, 4, 4, 3, 3, 2, 2, 1, 1, 0,
	127, 125, 123, 121, 119, 118, 116, 114, 113, 111, 109, 108, 106, 105, 103, 102,
	100, 99, 97, 96, 95, 93, 92, 91, 90, 88, 87, 86, 85, 84, 83, 82,
	80, 79, 78, 77, 76, 75, 74, 73, 72, 71, 70, 70, 69, 68, 67, 66,
	65, 64, 63, 63, 62, 61, 60, 59, 59, 58, 57, 56, 56, 55, 54, 53,
}

func estimate(f *sf.Format, a uint64, rm sf.Mode, root bool) (uint64, uint64) {
	neg := a & f.Sign
	x := a &^ f.Sign
	frac, bias := 23, 127
	if f == double {
		frac, bias = 52, 1023
	}
	mask := vmask(frac)
	inf := f.NaN &^ mask
	switch {
	case x > inf:
		if x < f.NaN {
			return f.NaN, sf.NV
		}
		return f.NaN, 0
	case x == 0:
		return neg | inf, sf.DZ
	case root && neg != 0:
		return f.NaN, sf.NV
	case x == inf:
		return neg, 0
	}
	exp, sig := int(x>>frac), x&mask
	if exp == 0 {
		exp = bits.Len64(sig) - frac
		sig = (sig << (1 - exp)) & mask
	}
	if root {
		index := uint64(exp&1)<<6 | sig>>(frac-6)
		sig = uint64(reciprocalSqrt7[index]) << (frac - 7)
		exp = (3*bias - 1 - exp) / 2
	} else {
		sig = uint64(reciprocal7[sig>>(frac-7)]) << (frac - 7)
		exp = 2*bias - 1 - exp
		if exp > 2*bias {
			if rm == sf.RTZ || rm == sf.RUP && neg != 0 || rm == sf.RDN && neg == 0 {
				inf--
			}
			return neg | inf, sf.NX | sf.OF
		}
		if exp <= 0 {
			return neg | (sig|1<<frac)>>(1-exp), 0
		}
	}
	return neg | uint64(exp)<<frac | sig, 0
}
