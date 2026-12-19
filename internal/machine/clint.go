package machine

import "fmt"

// Timebase 是每秒的虚拟时钟计数。普通指令推进一个 tick。
const Timebase = 100_000_000

// CLINT 为当前 hart 提供计时器和软件中断。
type CLINT struct {
	Base     uint64 // 物理起始地址
	MTime    uint64 // 当前计时值
	MTimeCmp uint64 // 计时值达到此值时，机器定时器中断挂起
	MSIP     bool   // 机器软件中断是否挂起
}

func (c *CLINT) access(offset uint64, size int, v uint64, write bool) (uint64, error) {
	if offset == 0 && size == 4 {
		if write {
			c.MSIP = v&1 != 0
		}
		if c.MSIP {
			return 1, nil
		}
		return 0, nil
	}
	var reg *uint64
	switch offset &^ 4 {
	case 0x4000:
		reg = &c.MTimeCmp
	case 0xbff8:
		reg = &c.MTime
	}
	if reg == nil || (size != 4 && size != 8) || offset%uint64(size) != 0 {
		return 0, fmt.Errorf("无效 CLINT 访问 %#x (%d 字节)", offset, size)
	}
	if size == 8 {
		if write {
			*reg = v
		}
		return *reg, nil
	}
	shift := (offset & 4) * 8
	if write {
		*reg = *reg&^(uint64(0xffffffff)<<shift) | (v&0xffffffff)<<shift
	}
	return *reg >> shift & 0xffffffff, nil
}
