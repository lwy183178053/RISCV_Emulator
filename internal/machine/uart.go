package machine

import "fmt"

// 16550 的必要寄存器。发送立即完成，LSR 的 THRE 和 TEMT 始终为 1。
func (u *UART) interrupt() bool {
	return u.ier&1 != 0 && len(u.RX) > 0 || u.ier&2 != 0 && u.txIRQ
}

func (u *UART) access(offset uint64, value byte, write bool) (uint64, error) {
	if u.lcr&0x80 != 0 && offset <= 1 {
		reg := &u.dll
		if offset == 1 {
			reg = &u.dlm
		}
		if write {
			*reg = value
		}
		return uint64(*reg), nil
	}
	if write {
		switch offset {
		case 0:
			if u.mcr&0x10 != 0 {
				u.RX = append(u.RX, value)
			} else {
				u.TX = append(u.TX, value)
			}
			u.txIRQ = true
		case 1:
			if value&2 != 0 && u.ier&2 == 0 {
				u.txIRQ = true
			}
			u.ier = value & 15
		case 2: // FCR
			u.fifo = value&1 != 0
			if value&2 != 0 {
				u.RX = nil
			}
		case 3:
			u.lcr = value
		case 4:
			u.mcr = value & 31
		case 5, 6: // 只读
		case 7:
			u.scr = value
		default:
			return 0, fmt.Errorf("未知 UART 寄存器 %#x", offset)
		}
		return 0, nil
	}
	switch offset {
	case 0:
		if len(u.RX) == 0 {
			return 0, nil
		}
		ch := u.RX[0]
		u.RX = u.RX[1:]
		return uint64(ch), nil
	case 1:
		return uint64(u.ier), nil
	case 2: // IIR，优先报告收到的数据
		var fifo uint64
		if u.fifo {
			fifo = 0xc0
		}
		if u.ier&1 != 0 && len(u.RX) > 0 {
			return fifo | 4, nil
		}
		if u.ier&2 != 0 && u.txIRQ {
			u.txIRQ = false
			return fifo | 2, nil
		}
		return fifo | 1, nil
	case 3:
		return uint64(u.lcr), nil
	case 4:
		return uint64(u.mcr), nil
	case 5:
		if len(u.RX) > 0 {
			return 0x61, nil
		}
		return 0x60, nil
	case 6:
		if u.mcr&0x10 != 0 {
			return uint64((u.mcr&1)<<5 | (u.mcr&2)<<3 | (u.mcr&12)<<4), nil
		}
		return 0xb0, nil
	case 7:
		return uint64(u.scr), nil
	}
	return 0, fmt.Errorf("未知 UART 寄存器 %#x", offset)
}
