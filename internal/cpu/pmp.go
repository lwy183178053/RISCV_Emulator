package cpu

// 16 条 PMP，地址粒度 4 字节。RV64 的 pmpcfg0 和 pmpcfg2 各存 8 条配置。
const (
	pmpcfg0  = 0x3a0
	pmpcfg2  = 0x3a2
	pmpaddr0 = 0x3b0
	pmpCount = 16

	readPerm    = 1
	writePerm   = 2
	executePerm = 4
	locked      = 0x80
)

func isPMP(addr uint32) bool {
	return addr == pmpcfg0 || addr == pmpcfg2 || addr >= pmpaddr0 && addr < pmpaddr0+pmpCount
}

func (c *CPU) config(i int) byte {
	return byte(c.CSR[pmpcfg0+2*(i/8)] >> (8 * (i % 8)))
}

type pmpRange struct {
	lo, hi uint64
	cfg    byte
}

func (c *CPU) writePMP(addr uint32, value uint64) {
	defer c.cachePMP()
	if addr >= pmpaddr0 {
		i := int(addr - pmpaddr0)
		// 锁定的 TOR 条目也会锁住前一条的地址（本条的下界）。
		if c.config(i)&locked != 0 || i+1 < pmpCount && c.config(i+1)&0x98 == locked|8 {
			return
		}
		c.CSR[addr] = value & ((1 << 54) - 1)
		return
	}
	for shift := 0; shift < 64; shift += 8 {
		if c.CSR[addr]>>shift&locked != 0 {
			continue
		}
		cfg := (value >> shift) & 0x9f
		if cfg&readPerm == 0 {
			cfg &^= writePerm
		}
		c.CSR[addr] = c.CSR[addr]&^(uint64(255)<<shift) | cfg<<shift
	}
}

// PMP 配置很少改变。写 CSR 时算好区间，访存时只需按原优先级检查。
// TOR 的下界来自前一项，因此改一个地址也可能改变相邻的区间。
func (c *CPU) cachePMP() {
	c.pmpN = 0
	for i := range pmpCount {
		cfg := c.config(i)
		lo, hi := c.region(i, cfg)
		if lo < hi {
			c.pmp[c.pmpN] = pmpRange{lo, hi, cfg}
			c.pmpN++
		}
	}
}

// 返回左闭右开的物理地址区间。
func (c *CPU) region(i int, cfg byte) (uint64, uint64) {
	a := c.CSR[pmpaddr0+i]
	switch cfg >> 3 & 3 {
	case 1: // TOR
		var lo uint64
		if i > 0 {
			lo = c.CSR[pmpaddr0+i-1] << 2
		}
		return lo, a << 2
	case 2: // NA4
		return a << 2, (a << 2) + 4
	case 3: // NAPOT，地址末尾连续的 1 越多，区间越大
		size := ((a + 1) &^ a) << 3
		lo := a << 2 &^ (size - 1)
		return lo, lo + size
	}
	return 0, 0
}

func (c *CPU) effective(perm byte) Privilege {
	if c.hlv {
		return Privilege(c.CSR[hstatus] >> 8 & 1)
	}
	if perm != executePerm && c.CSR[mstatus]&mprv != 0 {
		return Privilege(c.CSR[mstatus] >> 11 & 3)
	}
	return c.Priv
}

// 命中的第一条必须覆盖整个访问。M 模式可忽略未锁定条目的权限位。
func (c *CPU) allowed(addr uint64, size int, perm byte, priv Privilege) bool {
	end := addr + uint64(size)
	if end < addr {
		return false
	}
	for _, region := range c.pmp[:c.pmpN] {
		if addr >= region.hi || end <= region.lo {
			continue
		}
		if addr < region.lo || end > region.hi {
			return false
		}
		return priv == ModeM && region.cfg&locked == 0 || region.cfg&perm == perm
	}
	return priv == ModeM
}
