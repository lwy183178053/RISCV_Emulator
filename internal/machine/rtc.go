package machine

// Goldfish RTC 给 U-Boot 和 Linux 提供日历时间。以开机时的宿主机时间为起点，
// 之后与虚拟时钟同步。客机校时只改变本次运行的偏移量。
type RTC struct {
	base, alarm             uint64
	high                    uint32
	armed, enabled, pending bool
}

const rtcBase = 0x101000
const rtcIRQ = 11

func (r *RTC) now(ticks uint64) uint64 {
	return r.base + ticks
}

func (r *RTC) due(ticks uint64) bool {
	return r.armed && r.now(ticks) >= r.alarm
}

func (r *RTC) interrupt(ticks uint64) bool {
	if r.due(ticks) {
		r.armed, r.pending = false, true
	}
	return r.enabled && r.pending
}

func (r *RTC) access(ticks, offset uint64, v uint32, write bool) uint64 {
	now := r.now(ticks)
	switch offset {
	case 0:
		if write {
			r.base += uint64(v) - uint64(uint32(now))
		} else {
			r.high = uint32(now >> 32) // 读低 32 位时锁存高 32 位
		}
		return uint64(uint32(now))
	case 4:
		if write {
			r.base += (uint64(v) - (now >> 32)) << 32
		}
		return uint64(r.high)
	case 8:
		if write {
			r.alarm = r.alarm&^0xffffffff | uint64(v)
			r.armed = true
		}
		return uint64(uint32(r.alarm))
	case 12:
		if write {
			r.alarm = uint64(v)<<32 | uint64(uint32(r.alarm))
		}
		return r.alarm >> 32
	case 16:
		if write {
			r.enabled = v&1 != 0
		}
		if r.enabled {
			return 1
		}
	case 20:
		if write {
			r.armed = false
		}
	case 24:
		if r.armed {
			return 1
		}
	case 28:
		if write {
			r.pending = false
		}
	}
	return 0
}
