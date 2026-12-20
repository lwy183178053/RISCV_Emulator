package machine

import "fmt"

// 设备树公布的计时频率。每个 tick 为 1 ns，所有 hart 共用同一个 mtime。
const Timebase = 1_000_000_000

// CLINT 共享 mtime，每个 hart 有独立的定时器比较值和软件中断。
type CLINT struct {
	Base     uint64   // 物理起始地址
	MTime    uint64   // 当前计时值
	MTimeCmp []uint64 // 计时值达到此值时，机器定时器中断挂起
	MSIP     []bool   // 机器软件中断是否挂起
}

func (c *CLINT) access(offset uint64, size int, v uint64, write bool) (uint64, error) {
	if offset%4 == 0 && size == 4 && offset/4 < uint64(len(c.MSIP)) {
		id := offset / 4
		if write {
			c.MSIP[id] = v&1 != 0
		}
		if c.MSIP[id] {
			return 1, nil
		}
		return 0, nil
	}
	var reg *uint64
	switch {
	case (offset-0x4000)/8 < uint64(len(c.MTimeCmp)):
		reg = &c.MTimeCmp[(offset-0x4000)/8]
	case offset&^4 == 0xbff8:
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
