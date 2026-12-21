package cpu

import "math/bits"

const (
	eventBase = 0x320
	hpmBase   = 0xb00
	overflow  = uint64(1) << 63
)

func (c *CPU) readHPM(addr uint32) (uint64, bool) {
	switch {
	case addr >= 0x323 && addr <= 0x33f, addr >= 0xb03 && addr <= 0xb1f:
		return c.CSR[addr], true
	case addr >= 0xc03 && addr <= 0xc1f:
		mask := uint64(1) << (addr & 31)
		if c.Priv != ModeM && c.CSR[mcounteren]&mask == 0 || c.Priv == ModeU && c.CSR[scounteren]&mask == 0 {
			return 0, false
		}
		return c.CSR[addr-0x100], true
	case addr == scountovf:
		v := c.CSR[addr]
		if c.Priv != ModeM {
			v &= c.CSR[mcounteren]
		}
		if c.Virtual {
			v &= c.CSR[hcounteren]
		}
		return v, true
	}
	return 0, false
}

func (c *CPU) writeHPM(addr uint32, v uint64) bool {
	if addr < 0x323 || addr > 0x33f {
		return false
	}
	// 事件选择器是平台定义的。0 停止，1 周期，2 已退休指令。
	v &= 0xfc00000000000003
	if v&3 == 3 {
		v &^= 3
	}
	bit := uint32(1) << (addr & 31)
	c.hpmMask &^= bit
	if v&3 != 0 {
		c.hpmMask |= bit
	}
	c.CSR[scountovf] &^= uint64(bit)
	if v&overflow != 0 {
		c.CSR[scountovf] |= uint64(bit)
	}
	c.CSR[addr] = v
	return true
}

// SYSTEM 指令会结束当前执行段，按段首的权限过滤，MRET/SRET 仍计入原模式。
func (c *CPU) inhibited() uint64 {
	mask := c.CSR[mcountinhibit]
	if c.hpmMask == 0 {
		return mask
	}
	inhibitMode := [4]uint64{1 << 60, 1 << 61, 0, 1 << 62}[c.Priv]
	if c.Virtual {
		inhibitMode >>= 2
	}
	for m := c.hpmMask; m != 0; m &= m - 1 {
		i := bits.TrailingZeros32(m)
		if c.CSR[eventBase+i]&inhibitMode != 0 {
			mask |= 1 << i
		}
	}
	return mask
}

func (c *CPU) countEvents(inhibit, n uint64, retired bool) {
	for mask := c.hpmMask &^ uint32(inhibit); mask != 0; mask &= mask - 1 {
		index := bits.TrailingZeros32(mask)
		event := c.CSR[eventBase+index]
		if !retired && event&3 == 2 {
			continue
		}
		v := c.CSR[hpmBase+index] + n
		c.CSR[hpmBase+index] = v
		if v < n && event&overflow == 0 {
			c.CSR[eventBase+index] |= overflow
			c.CSR[scountovf] |= 1 << index
			c.CSR[mip] |= lcofi
		}
	}
}

// Sstc 允许内核直接安排下一次中断。STCE 未开时仍由 OpenSBI 写入 STIP。
func (c *CPU) TimerChanged() bool { return c.timerChanged }

func (c *CPU) SetSupervisorTime(now uint64) {
	c.timerChanged = false
	// mip 保存硬件比较器的输出，HS 通过 hvip 注入的中断单独合并。
	c.CSR[mip] &^= stip << 1
	if c.CSR[menvcfg]&stce != 0 {
		c.CSR[mip] &^= stip
		if now >= c.CSR[stimecmp] {
			c.CSR[mip] |= stip
		}
		if c.CSR[henvcfg]&stce != 0 && now+c.CSR[htimedelta] >= c.CSR[vstimecmp] {
			c.CSR[mip] |= stip << 1
		}
	}
}

func (c *CPU) UntilSupervisorTimer(now, ticks uint64) uint64 {
	if c.CSR[menvcfg]&stce != 0 {
		if cmp := c.CSR[stimecmp]; cmp > now {
			ticks = min(ticks, cmp-now)
		}
		if c.CSR[henvcfg]&stce != 0 {
			guest := now + c.CSR[htimedelta]
			// htimedelta 可以是负偏移。客机时钟回绕时原有 VSTIP 也可能撤销。
			if guest != 0 {
				ticks = min(ticks, -guest)
			}
			if cmp := c.CSR[vstimecmp]; cmp > guest {
				ticks = min(ticks, cmp-guest)
			}
		}
	}
	return ticks
}
