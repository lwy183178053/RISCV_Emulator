package cpu

import "math/bits"

// OPMVV / OPMVX 将乘除、扩宽运算、归约和掩码复用在同一组编码。
func (v *vOp) multiply() error {
	w, fn := v.w, v.fn
	dw, aw, bw := w, w, 0
	if v.form == 2 {
		bw = w
	}
	switch {
	case fn == 0x10:
		return v.scalarMove()
	case fn == 0x0e || fn == 0x0f:
		if v.form != 6 {
			return v.illegal()
		}
		return v.slide(v.src1(), true)
	case fn < 8 || fn >= 0x12 && fn < 0x20:
		if v.form != 2 {
			return v.illegal()
		}
		switch {
		case fn < 8:
			return v.reduceInt(false)
		case fn == 0x12:
			return v.unaryInt()
		case fn == 0x14:
			return v.maskPrefix()
		case fn == 0x17:
			return v.compress()
		case fn >= 0x18:
			return v.maskLogic()
		}
		return v.illegal()
	case fn >= 0x30:
		if fn == 0x39 || fn == 0x3e && v.form == 2 {
			return v.illegal()
		}
		dw = 2 * w
		if fn >= 0x34 && fn <= 0x37 {
			aw = dw
		}
	case fn >= 8 && fn <= 11, fn >= 0x20 && fn <= 0x27, fn >= 0x29 && fn&1 != 0:
	default:
		return v.illegal()
	}
	if !v.legal(dw, aw, bw) {
		return v.illegal()
	}
	scalar := v.src1() & vmask(w)
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		a, b := v.vget(v.a, i, aw), scalar
		if bw != 0 {
			b = v.vget(v.b, i, bw)
		}
		var value uint64
		switch fn {
		case 8, 9, 10, 11:
			// VAADD/VASUB 先各右移一位，避免 64 位相加时丢失第 65 位。
			ha, hb := a>>1, b>>1
			if fn&1 != 0 {
				ha, hb = uint64(int64(sext(a, w))>>1), uint64(int64(sext(b, w))>>1)
			}
			value = ha + hb + (a & b & 1)
			if fn&2 != 0 {
				value = ha - hb - (b &^ a & 1)
			}
			value = v.roundFixed(value, a^b, 1)
		case 0x20:
			value = divu(a, b)
		case 0x21:
			value = div(sext(a, w), sext(b, w))
		case 0x22:
			value = remu(a, b)
		case 0x23:
			value = rem(sext(a, w), sext(b, w))
		case 0x25:
			value = a * b
		case 0x24, 0x26, 0x27: // VMULHU、VMULHSU、VMULH
			if fn != 0x24 {
				a = sext(a, w)
			}
			if fn == 0x27 {
				b = sext(b, w)
			}
			if w < 64 {
				value = (a * b) >> w
			} else if fn == 0x24 {
				value = mulhu(a, b)
			} else if fn == 0x26 {
				value = mulhsu(a, b)
			} else {
				value = mulh(a, b)
			}
		case 0x29, 0x2b, 0x2d, 0x2f:
			d := v.vget(v.d, i, w)
			if fn&4 == 0 {
				a, d = d, a
			} // VMADD 和 VNMSUB 乘旧 vd，加到 vs2
			if fn&2 == 0 {
				value = d + a*b
			} else {
				value = d - a*b
			}
		case 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37:
			if fn&1 != 0 {
				a, b = sext(a, aw), sext(b, w)
			}
			if fn&2 == 0 {
				value = a + b
			} else {
				value = a - b
			}
		default: // VWMUL* 与 VWMACC* 的混合符号操作数顺序不同。
			if fn == 0x3a || fn == 0x3b || fn == 0x3d || fn == 0x3e {
				a = sext(a, w)
			}
			if fn == 0x3b || fn == 0x3d || fn == 0x3f {
				b = sext(b, w)
			}
			value = a * b
			if fn >= 0x3c {
				value += v.vget(v.d, i, dw)
			}
		}
		v.vput(v.d, i, dw, value)
	}
	return nil
}

func (v *vOp) unaryInt() error {
	aw := v.w
	switch v.b {
	case 2, 3, 4, 5, 6, 7:
		aw >>= 4 - (v.b >> 1)
	case 8, 9, 10, 12, 13, 14: // Zvbb
	default:
		return v.illegal()
	}
	if aw < 8 || !v.legal(v.w, aw, 0) {
		return v.illegal()
	}
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		value := v.vget(v.a, i, aw)
		switch v.b {
		case 3, 5, 7:
			value = sext(value, aw)
		case 8:
			value = bits.ReverseBytes64(bits.Reverse64(value))
		case 9:
			value = bits.ReverseBytes64(value) >> (64 - aw)
		case 10:
			value = bits.Reverse64(value) >> (64 - aw)
		case 12:
			value = uint64(bits.LeadingZeros64(value) - (64 - aw))
		case 13:
			value = uint64(min(aw, bits.TrailingZeros64(value)))
		case 14:
			value = uint64(bits.OnesCount64(value))
		}
		v.vput(v.d, i, v.w, value)
	}
	return nil
}

// 归约的初值和结果各占一个元素，允许与源寄存器重叠，最后才写回。
func (v *vOp) reductionOK(dw int) bool {
	src := v.group(v.a, v.w)
	// 扩宽归约的初值和源向量不能以两种元素宽度读取同一寄存器。
	return dw <= 64 && v.start == 0 && src.valid() &&
		(dw == v.w || !src.overlaps(vGroup{v.b, dw, vlen})) &&
		(!v.masked || v.a != 0 && v.b != 0)
}

func (v *vOp) reduceInt(wide bool) error {
	dw := v.w
	if wide {
		dw *= 2
	}
	if !v.reductionOK(dw) {
		return v.illegal()
	}
	value := v.vget(v.b, 0, dw)
	for i := 0; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		a := v.vget(v.a, i, v.w)
		switch v.fn {
		case 0, 0x30:
			value += a
		case 1:
			value &= a
		case 2:
			value |= a
		case 3:
			value ^= a
		case 4:
			value = min(value, a)
		case 5:
			value = minOp(sext(value, dw), sext(a, dw))
		case 6:
			value = max(value, a)
		case 7:
			value = maxOp(sext(value, dw), sext(a, dw))
		case 0x31:
			value += sext(a, v.w)
		}
	}
	if v.n > 0 {
		v.vput(v.d, 0, dw, value)
	}
	return nil
}
