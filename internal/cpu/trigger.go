package cpu

const (
	tselect      = 0x7a0
	tdata1       = 0x7a1
	tdata2       = 0x7a2
	tinfo        = 0x7a4
	triggerGuest = 3 << 23 // mcontrol6 的 VU、VS 使能位
)

// 每个触发器精确匹配一个虚拟地址，命中时在执行或读写之前报告断点。
type trigger struct {
	control, address uint64
}

func (c *CPU) configureTrigger(v uint64) {
	// 只支持地址相等、action=0、timing=before，不进入外部调试模式。
	mask := uint64(0x5f) // M、S、U 和执行、写、读
	kind := v >> 60
	if kind == 6 {
		mask |= triggerGuest
	} else {
		kind = 2
	}
	c.triggers[c.CSR[tselect]].control = kind<<60 | v&mask
	c.watch = 0
	for _, t := range c.triggers {
		if t.control&(0x58|triggerGuest) != 0 {
			c.watch |= byte(t.control & 7)
		}
	}
}

func (c *CPU) breakpoint(addr uint64, perm byte) bool {
	// 同级陷阱处理期间抑制触发器，否则保存现场时可能再次命中。
	if c.Priv == ModeM && c.CSR[mstatus]&mIE == 0 {
		return false
	}
	mode := uint64(1) << (3 + c.Priv)
	if c.Virtual {
		mode = 1 << (23 + c.Priv)
	}
	if c.Priv == ModeS && c.CSR[medeleg]&8 != 0 {
		if !c.Virtual && c.CSR[mstatus]&sIE == 0 ||
			c.Virtual && c.CSR[hedeleg]&8 != 0 && c.CSR[vsstatus]&sIE == 0 {
			return false
		}
	}
	for _, t := range c.triggers {
		if t.address == addr && t.control&mode != 0 && byte(t.control)&perm != 0 {
			return true
		}
	}
	return false
}
