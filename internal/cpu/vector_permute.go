package cpu

// 整数与浮点共用移位、插入和合并。仅 slide1 的 scalar 用作插入值，
// 普通 slide 的偏移使用完整 XLEN，不能截断成 SEW 位。
func (v *vOp) slide(scalar uint64, one bool) error {
	up := v.fn == 0x0e
	if !v.legal(v.w, v.w, 0) || up && v.d == v.a {
		return v.illegal()
	}
	offset := scalar
	if one {
		offset = 1
	}
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		var value uint64
		switch {
		case one && (up && i == 0 || !up && i == v.n-1):
			value = scalar
		case up:
			if offset > uint64(i) {
				continue
			}
			value = v.vget(v.a, i-int(offset), v.w)
		case offset < uint64(v.limit-i):
			value = v.vget(v.a, i+int(offset), v.w)
		}
		v.vput(v.d, i, v.w, value)
	}
	return nil
}

func (v *vOp) gather() error {
	bwidth, idx := 0, v.src1()
	switch v.form {
	case 0:
		bwidth = v.w
		if v.fn == 0x0e {
			bwidth = 16
		} // VRGATHEREI16
	case 3:
		idx = uint64(v.b)
	}
	d := v.group(v.d, v.w)
	if !v.legal(v.w, v.w, bwidth) || v.d == v.a || bwidth != 0 && d.overlaps(v.group(v.b, bwidth)) {
		return v.illegal()
	}
	for i := v.start; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		if bwidth != 0 {
			idx = v.vget(v.b, i, bwidth)
		}
		var value uint64
		if idx < uint64(v.limit) {
			value = v.vget(v.a, int(idx), v.w)
		}
		v.vput(v.d, i, v.w, value)
	}
	return nil
}

// VMERGE 的 v0 是选择位，两种取值都写回。vm=1 且 vs2=0 表示 VMV。
func (v *vOp) merge(scalar uint64) error {
	aw, bw := 0, 0
	if v.masked {
		aw = v.w
	} else if v.a != 0 {
		return v.illegal()
	}
	if v.form == 0 {
		bw = v.w
	}
	if !v.legal(v.w, aw, bw) {
		return v.illegal()
	}
	for i := v.start; i < v.n; i++ {
		value := scalar
		if !v.active(i) {
			value = v.vget(v.a, i, v.w)
		} else if bw != 0 {
			value = v.vget(v.b, i, bw)
		}
		v.vput(v.d, i, v.w, value)
	}
	return nil
}

func (v *vOp) wholeMove() error {
	regs := v.b + 1
	if v.masked || regs > 8 || regs&(regs-1) != 0 || v.d%regs != 0 || v.a%regs != 0 {
		return v.illegal()
	}
	for i := v.start; i < regs*vlen/v.w; i++ {
		v.vput(v.d, i, v.w, v.vget(v.a, i, v.w))
	}
	return nil
}

func (v *vOp) compress() error {
	d := v.group(v.d, v.w)
	if v.masked || v.start != 0 || !v.legal(v.w, v.w, 1) || v.d == v.a || d.overlaps(v.group(v.b, 1)) {
		return v.illegal()
	}
	pos := 0
	for i := 0; i < v.n; i++ {
		if v.vget(v.b, i, 1) != 0 {
			v.vput(v.d, pos, v.w, v.vget(v.a, i, v.w))
			pos++
		}
	}
	return nil
}

// 标量搬运只访问第 0 个元素，忽略 LMUL。读取时即使 vl=0 也要写回标量。
func (v *vOp) scalarMove() error {
	if v.form == 2 && (v.b == 16 || v.b == 17) { // VCPOP.M / VFIRST.M
		if v.start != 0 {
			return v.illegal()
		}
		var count uint64
		for i := 0; i < v.n; i++ {
			if v.active(i) && v.vget(v.a, i, 1) != 0 {
				if v.b == 17 {
					return v.putX(uint64(i))
				}
				count++
			}
		}
		if v.b == 17 {
			return v.putX(^uint64(0))
		}
		return v.putX(count)
	}
	if v.masked {
		return v.illegal()
	}
	if v.form < 4 {
		if v.b != 0 {
			return v.illegal()
		}
		value := v.vget(v.a, 0, v.w)
		if v.form == 1 {
			return v.fp().putF(value, 0)
		}
		return v.putX(sext(value, v.w))
	}
	if v.a != 0 {
		return v.illegal()
	}
	// 标量写入只有第 0 个元素，非零 vstart 表示该元素已完成。
	if v.start == 0 && v.n != 0 {
		value := v.src1()
		if v.form == 5 {
			value = v.fp().readF(uint32(v.b))
		}
		v.vput(v.d, 0, v.w, value)
	}
	return nil
}

// VMSBF、VMSOF、VMSIF 和 VIOTA 只统计掩码允许的源位。
func (v *vOp) maskPrefix() error {
	width := 1
	switch v.b {
	case 1, 2, 3:
	case 16: // VIOTA
		width = v.w
	case 17: // VID
		if v.a != 0 || !v.legal(v.w, 0, 0) {
			return v.illegal()
		}
		for i := v.start; i < v.n; i++ {
			if v.active(i) {
				v.vput(v.d, i, v.w, uint64(i))
			}
		}
		return nil
	default:
		return v.illegal()
	}
	d := v.group(v.d, width)
	if v.start != 0 || !d.valid() || d.overlaps(v.group(v.a, 1)) || v.masked && v.d == 0 {
		return v.illegal()
	}
	var count uint64
	for i := 0; i < v.n; i++ {
		if !v.active(i) {
			continue
		}
		bit := v.vget(v.a, i, 1)
		value := count
		switch v.b {
		case 1:
			value = vbool(count == 0 && bit == 0)
		case 2:
			value = vbool(count == 0 && bit != 0)
		case 3:
			value = vbool(count == 0)
		}
		v.vput(v.d, i, width, value)
		count += bit
	}
	return nil
}

func (v *vOp) maskLogic() error {
	if v.masked {
		return v.illegal()
	}
	for i := v.start; i < v.n; i++ {
		a, b := v.vget(v.a, i, 1), v.vget(v.b, i, 1)
		var value uint64
		switch v.fn {
		case 0x18:
			value = a &^ b
		case 0x19:
			value = a & b
		case 0x1a:
			value = a | b
		case 0x1b:
			value = a ^ b
		case 0x1c:
			value = a | ^b
		case 0x1d:
			value = ^(a & b)
		case 0x1e:
			value = ^(a | b)
		case 0x1f:
			value = ^(a ^ b)
		}
		v.vput(v.d, i, 1, value)
	}
	return nil
}

func vbool(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}
