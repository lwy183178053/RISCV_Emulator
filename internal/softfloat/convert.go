package softfloat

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
	if width == 32 {
		if unsigned {
			a = uint64(uint32(a))
		} else {
			a = uint64(int32(a))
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
