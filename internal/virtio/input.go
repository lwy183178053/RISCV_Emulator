package virtio

import (
	"errors"
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// InputEvent 使用 Linux evdev 的事件类型、按键或轴编号和值。
type InputEvent struct {
	Type, Code uint16
	Value      int32
}

type Input struct {
	Device
	kind byte
	LEDs byte // Num Lock、Caps Lock、Scroll Lock
}

const (
	keyboard = iota + 1
	tablet
	touchscreen
)

func NewKeyboard() *Input    { return newInput(keyboard) }
func NewPointer() *Input     { return newInput(tablet) }
func NewTouchscreen() *Input { return newInput(touchscreen) }

func (i *Input) IsTouchscreen() bool { return i != nil && i.kind == touchscreen }

func newInput(kind byte) *Input {
	i := &Input{kind: kind}
	i.id = 18
	i.initQueues(nil, i.status)
	i.configWrite = i.selectConfig
	i.reset = func() {
		clear(i.config[:])
		i.LEDs = 0
	}
	return i
}

// 驱动先写 select 和 subsel，再从偏移 2、8 读取长度和数据。
func (i *Input) selectConfig(offset uint64, size int, v uint32) bool {
	if offset == 0 && size == 2 {
		le.PutUint16(i.config[:], uint16(v))
	} else if offset < 2 && size == 1 {
		i.config[offset] = byte(v)
	} else {
		return false
	}
	clear(i.config[2:])
	sub, data := i.config[1], i.config[8:]
	var n int
	switch i.config[0] {
	case 1: // ID_NAME
		if sub == 0 {
			names := [...]string{"", "MyRV64 Keyboard", "MyRV64 Tablet", "MyRV64 Touchscreen"}
			n = copy(data, names[i.kind])
		}
	case 3: // ID_DEVIDS
		if sub == 0 {
			le.PutUint16(data, 6) // BUS_VIRTUAL
			le.PutUint16(data[2:], 0x1af4)
			data[4], data[6] = i.kind, 1
			n = 8
		}
	case 0x10: // PROP_BITS
		if i.kind == touchscreen && sub == 0 {
			data[0], n = 1<<1, 1 // INPUT_PROP_DIRECT，触点直接对应屏幕位置
		}
	case 0x11: // EV_BITS
		switch {
		case i.kind == touchscreen && sub == 1:
			data[330/8], n = 1<<(330%8), 42 // BTN_TOUCH
		case i.kind == tablet && sub == 1:
			data[272/8], n = 0x1f, 35 // BTN_LEFT 至 BTN_EXTRA
		case i.kind == tablet && sub == 2:
			data[0], data[1], n = 1<<6, 1, 2 // 水平、垂直滚轮
		case i.kind != keyboard && sub == 3:
			data[0], n = 3, 1 // ABS_X、ABS_Y
		case i.kind == keyboard && sub == 1:
			for code := 1; code <= 127; code++ {
				data[code/8] |= 1 << (code % 8)
			}
			n = 16
		case i.kind == keyboard && sub == 17:
			data[0], n = 7, 1 // EV_LED
		case i.kind == keyboard && sub == 20:
			data[0], n = 3, 1 // EV_REP，交给系统处理按键重复
		}
	case 0x12: // ABS_INFO
		if i.kind != keyboard && sub <= 1 {
			le.PutUint32(data[4:], 32767)
			n = 20
		}
	}
	i.config[2] = byte(n)
	return true
}

func (i *Input) status(t *transfer) error {
	var event [8]byte
	n := 0
	for _, b := range t.chain {
		if b.write {
			return fmt.Errorf("输入状态队列要求可读缓冲区")
		}
		n += copy(event[n:], b.data)
	}
	if n != len(event) {
		return fmt.Errorf("输入状态事件过短")
	}
	if code := le.Uint16(event[2:]); i.kind == keyboard && le.Uint16(event[:]) == 17 && code < 3 {
		i.LEDs &^= 1 << code
		if le.Uint32(event[4:]) != 0 {
			i.LEDs |= 1 << code
		}
	}
	return nil
}

// ErrInputBusy 表示驱动还未补充足够的描述符。整组事件可以稍后重试。
var ErrInputBusy = errors.New("输入队列已满")

// Send 在两轮执行之间投递一组事件及结尾的 SYN_REPORT。
func (i *Input) Send(ram *memory.RAM, events ...InputEvent) error {
	q := &i.regs.queues[0]
	if len(events) == 0 || !i.dmaEnabled() || !q.ready || len(events) >= int(q.size) {
		return nil
	}
	available, err := q.pending(ram)
	if err != nil {
		return err
	}
	if available <= len(events) {
		return ErrInputBusy
	}
	return i.consume(ram, 0, len(events)+1, func(t *transfer) error {
		var data [8]byte
		if len(events) != 0 {
			e := events[0]
			events = events[1:]
			le.PutUint16(data[:], e.Type)
			le.PutUint16(data[2:], e.Code)
			le.PutUint32(data[4:], uint32(e.Value))
		}
		for _, b := range t.chain {
			if !b.write {
				return fmt.Errorf("输入事件队列要求可写缓冲区")
			}
		}
		return t.chain.write(data[:])
	})
}
