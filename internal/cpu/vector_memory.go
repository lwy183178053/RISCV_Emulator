package cpu

// LOAD-FP / STORE-FP 同时编码整组搬运、按位掩码、连续、跨步长及索引访存。
// 段访存的 vstart 以整个段为单位。遇到访存异常，下一次从该段重新开始。
func (v *vOp) memoryOp() error {
	store := v.i&0x20 != 0
	mode, fields := int(v.i>>26)&3, int(v.i>>29)+1
	width := [...]int{8, 0, 0, 0, 0, 16, 32, 64}[v.form]
	if width == 0 || v.i&(1<<28) != 0 {
		return v.illegal()
	}
	index, group, count := 0, 1, v.n
	short := false
	switch {
	case mode == 0 && v.a == 8: // VL<nf>RE<eew> / VS<nf>R，不依赖 vtype 和 vl。
		if v.masked || fields&(fields-1) != 0 || v.d%fields != 0 || store && width != 8 {
			return v.illegal()
		}
		count, fields = fields*vlen/width, 1
	case v.w == 0:
		return v.illegal()
	case mode == 0 && v.a == 11: // VLM/VSM 的计数和 vstart 都以字节为单位。
		if fields != 1 || width != 8 || v.masked {
			return v.illegal()
		}
		count = (count + 7) / 8
	default:
		if mode == 0 && v.a != 0 {
			if store || v.a != 16 {
				return v.illegal()
			}
			short = true
		}
		if mode&1 != 0 {
			index, width = width, v.w
		}
		data := v.group(v.d, width)
		group = data.regs()
		if !data.valid() || fields*group > 8 || v.d+fields*group > 32 || v.masked && v.d == 0 {
			return v.illegal()
		}
		if index != 0 {
			idx := v.group(v.a, index)
			if !idx.valid() || v.masked && v.a == 0 {
				return v.illegal()
			}
			for j := 0; j < fields; j++ {
				if data.overlaps(idx) {
					if store && width != index || !store && (fields > 1 || !data.canWrite(idx)) {
						return v.illegal()
					}
				}
				data.reg += group
			}
		}
	}
	size := width / 8
	base, stride := v.src1(), uint64(fields*size)
	if mode == 2 {
		stride = v.src2()
	}
	for i := v.start; i < count; i++ {
		if !v.active(i) {
			continue
		}
		addr := base + uint64(i)*stride
		if index != 0 {
			addr = base + v.vget(v.a, i, index)
		}
		for j := 0; j < fields; j++ {
			reg := v.d + j*group
			if store {
				if err := v.store(addr, size, v.vget(reg, i, width)); err != nil {
					return v.memoryFault(i, err)
				}
			} else {
				value, err := v.read(addr, size, readPerm)
				if err != nil {
					// VLE*FF 仅将第 0 个元素之后的访存故障转成短读，不能丢失断点。
					if e, ok := err.(*Exception); ok && short && i > 0 && e.Code != 3 {
						v.CSR[vl] = uint64(i)
						return nil
					}
					return v.memoryFault(i, err)
				}
				v.vput(reg, i, width, value)
			}
			addr += uint64(size)
		}
	}
	return nil
}

func (v *vOp) memoryFault(i int, err error) error {
	v.CSR[vstart] = uint64(i)
	v.dirtyVector()
	return err
}
