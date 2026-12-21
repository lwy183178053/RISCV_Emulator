package cpu

// V 1.0，VLEN=128、ELEN=64。v0 既可存普通数据，也可按位作为掩码。
const (
	vlen = 128
	vill = uint64(1) << 63

	vstart = 0x008
	vxsat  = 0x009
	vxrm   = 0x00a
	vcsr   = 0x00f
	vl     = 0xc20
	vtype  = 0xc21
	vlenb  = 0xc22
)

type vectorState struct {
	V [32 * vlen / 64]uint64 // 集中存放寄存器，LMUL>1 时自然跨越相邻的寄存器。
}

func (c *CPU) readVectorCSR(addr uint32) (uint64, bool) {
	if !c.vectorEnabled() {
		return 0, false
	}
	switch addr {
	case vstart, vcsr, vl, vtype:
		return c.CSR[addr], true
	case vlenb:
		return vlen / 8, true
	case vxsat:
		return c.CSR[vcsr] & 1, true
	case vxrm:
		return c.CSR[vcsr] >> 1, true
	}
	return 0, false
}

func (c *CPU) writeVectorCSR(addr uint32, value uint64) {
	switch addr {
	case vstart:
		c.CSR[vstart] = value & (vlen - 1)
	case vcsr:
		c.CSR[vcsr] = value & 7
	case vxsat:
		c.CSR[vcsr] = c.CSR[vcsr]&6 | value&1
	case vxrm:
		c.CSR[vcsr] = c.CSR[vcsr]&1 | (value&3)<<1
	default:
		return
	}
	c.dirtyVector()
}

// w 是以位为单位的元素宽度。包含掩码在内的每个元素都完整落在一个 uint64 中。
func vmask(w int) uint64 { return uint64(1)<<w - 1 }

func (v *vectorState) vget(reg, i, w int) uint64 {
	bit := reg*vlen + i*w
	return v.V[bit>>6] >> (bit & 63) & vmask(w)
}

func (v *vectorState) vput(reg, i, w int, value uint64) {
	bit := reg*vlen + i*w
	dst, shift, mask := &v.V[bit>>6], bit&63, vmask(w)
	*dst = *dst&^(mask<<shift) | (value&mask)<<shift
}

// LMUL 用八分之一寄存器为单位计算，支持 mf8 到 m8。小数 LMUL 限制最大 SEW。
func vectorShape(t uint64) (sew, limit int) {
	if t > 0xff || t&7 == 4 {
		return 0, 0
	}
	sew = 8 << (t >> 3 & 7)
	lmul8 := 1 << ((t + 3) & 7)
	if sew > 64 || sew > 8*lmul8 {
		return 0, 0
	}
	return sew, (vlen / 8) * lmul8 / sew
}

func vset(s *step) error {
	if !s.vectorEnabled() {
		return s.illegal()
	}
	t, avl := uint64(s.i>>20), s.src1()
	switch {
	case s.i>>30 == 3: // VSETIVLI
		t, avl = t&0x3ff, uint64(s.i.rs1())
	case s.i>>25 == 0x40: // VSETVL
		t = s.src2()
	case s.i>>31 != 0:
		return s.illegal()
	}
	_, limit := vectorShape(t)
	if s.i>>30 != 3 && s.i.rs1() == 0 {
		avl = uint64(limit)
		if s.i.rd() == 0 {
			// rs1=rd=x0 仅用于改变元素布局且保持 VLMAX 和 vl 不变。
			_, old := vectorShape(s.CSR[vtype])
			if limit != old {
				limit = 0
			}
			avl = s.CSR[vl]
		}
	}
	if limit == 0 {
		t = vill
	}
	s.CSR[vtype], s.CSR[vl], s.CSR[vstart] = t, min(avl, uint64(limit)), 0
	s.dirtyVector()
	return s.putX(s.CSR[vl])
}

var vectorOps = []operation{
	{0x707f, 0x7057, vset},
	{0x007f, 0x0057, vector},
	{0x007f, 0x0007, vector},
	{0x007f, 0x0027, vector},
}

// 按 RISC-V 操作数顺序，a 取自 vs2，b 取自 vs1、标量寄存器或立即数。
// SEW 是位数，limit 是当前布局的 VLMAX。尾部和未激活元素总是保留原值。
type vOp struct {
	*step
	d, a, b            int
	fn, form           int
	w, limit, start, n int
	masked             bool
}

func vector(s *step) error {
	if !s.vectorEnabled() {
		return s.illegal()
	}
	i := s.i
	w, limit := vectorShape(s.CSR[vtype])
	v := vOp{
		step: s, d: int(i.rd()), a: int(i.rs2()), b: int(i.rs1()),
		fn: int(i >> 26), form: int(i.funct3()), masked: i&(1<<25) == 0,
		w: w, limit: limit, start: int(s.CSR[vstart]), n: int(s.CSR[vl]),
	}
	var err error
	switch {
	case i&127 != 0x57:
		err = v.memoryOp()
	case w == 0:
		return s.illegal()
	case v.form == 1 || v.form == 5:
		err = v.floating()
	case v.form == 2 || v.form == 6:
		err = v.multiply()
	default:
		err = v.integer()
	}
	if err == nil {
		s.CSR[vstart] = 0
		s.dirtyVector()
	}
	return err
}

func (v *vOp) active(i int) bool { return !v.masked || v.vget(0, i, 1) != 0 }

// 由元素个数和 EEW 反推寄存器组大小。bitCount 可小于一个寄存器（小数 EMUL）。
type vGroup struct {
	reg, w, bitCount int
}

func (v *vOp) group(reg, w int) vGroup {
	if w == 1 {
		return vGroup{reg, 1, vlen}
	}
	return vGroup{reg, w, w * v.limit}
}

func (g vGroup) regs() int { return max(1, g.bitCount/vlen) }
func (g vGroup) valid() bool {
	return (g.w == 1 || g.w >= 8 && g.w <= 64) && g.bitCount >= vlen/8 && g.bitCount <= vlen*8 && g.reg%g.regs() == 0
}
func (g vGroup) overlaps(h vGroup) bool {
	return g.reg < h.reg+h.regs() && h.reg < g.reg+g.regs()
}

// 缩窄时允许覆盖源寄存器组的低端，扩宽时只允许源位于目标的高端。
// 这样逐个写回时，尚未读取的源元素不会被覆盖。
func (d vGroup) canWrite(src vGroup) bool {
	if !d.overlaps(src) || d.w == src.w {
		return true
	}
	if d.w < src.w {
		return d.reg == src.reg
	}
	return src.bitCount >= vlen && d.reg+d.regs() == src.reg+src.regs()
}

// 宽度为 0 表示这个位置没有向量源，例如 vx 的标量或一元指令的子操作码。
func (v *vOp) legal(dw, aw, bw int) bool {
	d, a, b := v.group(v.d, dw), v.group(v.a, aw), v.group(v.b, bw)
	if !d.valid() || v.masked && v.d == 0 && dw != 1 {
		return false
	}
	for _, src := range [...]vGroup{a, b} {
		if src.w == 0 {
			continue
		}
		if !src.valid() || !d.canWrite(src) || v.masked && src.reg == 0 && src.w != 1 {
			return false
		}
		// 整数和浮点扩宽乘加都把旧目标当作宽源，禁止窄源与它重叠。
		if v.fn >= 0x3c && d.overlaps(src) {
			return false
		}
	}
	return aw == 0 || bw == 0 || aw == bw || !a.overlaps(b)
}
