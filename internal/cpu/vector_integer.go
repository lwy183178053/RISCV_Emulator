package cpu

import "math/bits"

// OPIVV / OPIVX / OPIVI。标量和立即数在循环外准备。比较和进位结果每个元素仅占一位。
func (v *vOp) integer() error {
	w, fn := v.w, v.fn
	dw, aw, bw := w, w, 0
	scalar := v.src1()
	switch v.form {
	case 0:
		bw = w
		if fn == 3 || fn == 0x0f || fn == 0x1e || fn == 0x1f {
			return v.illegal()
		}
	case 3:
		scalar = sext(uint64(v.b), 5)
		switch fn {
		case 0, 3, 9, 10, 11, 0x10, 0x11, 0x17, 0x18, 0x19, 0x1c, 0x1d, 0x1e, 0x1f, 0x20, 0x21:
		case 0x0c, 0x0e, 0x0f, 0x25, 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x35:
			scalar = uint64(v.b)
		case 0x14, 0x15: // VROR.VI 的第六位立即数在指令 bit 26。
			scalar, fn = uint64(v.b|(fn&1)<<5), 0x14
		case 0x27:
			return v.wholeMove()
		default:
			return v.illegal()
		}
	}
	switch fn {
	case 0x0c, 0x0e:
		if fn == 0x0c || v.form == 0 {
			return v.gather()
		}
		return v.slide(scalar, false)
	case 0x0f:
		return v.slide(scalar, false)
	case 0x10, 0x12:
		if !v.masked {
			return v.illegal()
		}
	case 0x11, 0x13, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f:
		dw = 1
	case 0x17:
		return v.merge(scalar)
	case 0x2c, 0x2d, 0x2e, 0x2f:
		aw = 2 * w
	case 0x30, 0x31:
		if v.form != 0 {
			return v.illegal()
		}
		return v.reduceInt(true)
	case 0x35: // VWSLL
		dw = 2 * w
	default:
		if fn == 8 || fn == 13 || fn == 0x16 || fn == 0x24 || fn == 0x26 || fn > 0x2f {
			return v.illegal()
		}
	}
	if !v.legal(dw, aw, bw) {
		return v.illegal()
	}
	mask := vmask(w)
	carryOp := fn >= 0x10 && fn <= 0x13
	for i := v.start; i < v.n; i++ {
		if !carryOp && !v.active(i) {
			continue
		}
		a, b := v.vget(v.a, i, aw), scalar&mask
		if bw != 0 {
			b = v.vget(v.b, i, bw)
		}
		shift := int(b) & (aw - 1)
		var value uint64
		switch fn {
		case 0:
			value = a + b
		case 1:
			value = a &^ b // VANDN
		case 2:
			value = a - b
		case 3:
			value = b - a
		case 4:
			value = min(a, b)
		case 5:
			value = minOp(sext(a, w), sext(b, w))
		case 6:
			value = max(a, b)
		case 7:
			value = maxOp(sext(a, w), sext(b, w))
		case 9:
			value = a & b
		case 10:
			value = a | b
		case 11:
			value = a ^ b
		case 0x10, 0x11, 0x12, 0x13:
			// VADC/VSBC 把 v0 当作进位输入，所有元素都要计算。
			var carry uint64
			if v.masked {
				carry = v.vget(0, i, 1)
			}
			if fn < 0x12 {
				value, carry = bits.Add64(a, b, carry)
				if w < 64 {
					carry = value >> w
				}
			} else {
				value, carry = bits.Sub64(a, b, carry)
			}
			if fn&1 != 0 {
				value = carry
			}
		case 0x14:
			value = a>>shift | a<<(w-shift)
		case 0x15:
			value = a<<shift | a>>(w-shift)
		case 0x18:
			value = vbool(a == b)
		case 0x19:
			value = vbool(a != b)
		case 0x1a:
			value = vbool(a < b)
		case 0x1b:
			value = vbool(int64(sext(a, w)) < int64(sext(b, w)))
		case 0x1c:
			value = vbool(a <= b)
		case 0x1d:
			value = vbool(int64(sext(a, w)) <= int64(sext(b, w)))
		case 0x1e:
			value = vbool(a > b)
		case 0x1f:
			value = vbool(int64(sext(a, w)) > int64(sext(b, w)))
		case 0x20, 0x21, 0x22, 0x23:
			value = v.saturating(a, b)
		case 0x25:
			value = a << shift
		case 0x27:
			value = v.fracMul(a, b)
		case 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f:
			if fn&1 != 0 {
				a = sext(a, aw)
			}
			value = a >> shift
			if fn&1 != 0 {
				value = uint64(int64(a) >> shift)
			}
			if fn&2 != 0 {
				value = v.roundFixed(value, a, shift)
			}
			if fn >= 0x2e {
				value = v.clip(value, fn&1 != 0)
			}
		case 0x35:
			value = a << (int(b) & (dw - 1))
		}
		v.vput(v.d, i, dw, value)
	}
	return nil
}

// vxrm 控制定点舍入。q 为右移后的商，x 的低 n 位是舍弃部分。
func (v *vOp) roundFixed(q, x uint64, n int) uint64 {
	if n == 0 {
		return q
	}
	rest, half := x&vmask(n), uint64(1)<<(n-1)
	switch v.CSR[vcsr] >> 1 {
	case 0:
		return q + vbool(rest >= half) // RNU
	case 1:
		return q + vbool(rest > half || rest == half && q&1 != 0) // RNE
	case 3:
		return q | vbool(rest != 0) // ROD
	}
	return q // RDN
}

func (v *vOp) sat(bound uint64) uint64 {
	v.CSR[vcsr] |= 1
	return bound
}

func (v *vOp) clip(value uint64, signed bool) uint64 {
	if signed {
		high := int64(vmask(v.w - 1))
		if int64(value) > high {
			return v.sat(uint64(high))
		}
		if int64(value) < ^high {
			return v.sat(uint64(^high))
		}
	} else if value > vmask(v.w) {
		return v.sat(vmask(v.w))
	}
	return value
}

func (v *vOp) saturating(a, b uint64) uint64 {
	sign := uint64(1) << (v.w - 1)
	mask := vmask(v.w)
	sum := a + b
	switch v.fn {
	case 0x20: // VSADDU
		if a > mask-b {
			return v.sat(mask)
		}
	case 0x22: // VSSUBU
		if a < b {
			return v.sat(0)
		}
		return a - b
	default:
		overflow := (a ^ sum) & (b ^ sum)
		if v.fn == 0x23 {
			sum = a - b
			overflow = (a ^ b) & (a ^ sum)
		}
		if overflow&sign != 0 {
			if a&sign != 0 {
				return v.sat(sign)
			}
			return v.sat(sign - 1)
		}
	}
	return sum
}

// VSMUL 的有符号乘积先右移 SEW-1 位。只有最小负数自乘超出正数上限。
func (v *vOp) fracMul(a, b uint64) uint64 {
	sign := uint64(1) << (v.w - 1)
	if a == sign && b == sign {
		return v.sat(sign - 1)
	}
	a, b = sext(a, v.w), sext(b, v.w)
	lo := a * b
	q := uint64(int64(lo) >> (v.w - 1))
	if v.w == 64 {
		q = mulh(a, b)<<1 | lo>>63
	}
	return v.roundFixed(q, lo, v.w-1)
}
