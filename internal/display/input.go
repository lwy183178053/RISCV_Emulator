package display

import (
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

// 只在模拟器线程上记录实际按下的键。窗口失去焦点、断开或切换时统一释放。
type inputState struct {
	keys    [128]bool
	buttons byte
	pending []byte
}

// 队列暂满时保留原事件等待下一轮，尤其不能丢掉松键或失焦通知。
func (s *inputState) poll(m *machine.Machine, v *viewer) error {
	for range 8 {
		if s.pending == nil {
			if v == nil || len(v.events) == 0 {
				return nil
			}
			s.pending = <-v.events
		}
		if err := s.send(m, s.pending); err != nil {
			if err == virtio.ErrInputBusy {
				return nil
			}
			return err
		}
		s.pending = nil
	}
	return nil
}

func (s *inputState) send(m *machine.Machine, b []byte) error {
	switch b[0] {
	case 2:
		return s.key(m, b[1], b[2])
	case 3:
		if m.Pointer.IsTouchscreen() {
			return s.touch(m, b[5]&1, le.Uint16(b[1:]), le.Uint16(b[3:]))
		}
		ev := []virtio.InputEvent{
			{Type: 3, Code: 0, Value: int32(le.Uint16(b[1:]))},
			{Type: 3, Code: 1, Value: int32(le.Uint16(b[3:]))},
		}
		if b[6] != 0 {
			ev = append(ev, virtio.InputEvent{Type: 2, Code: 6, Value: int32(int8(b[6]))})
		}
		if b[7] != 0 {
			ev = append(ev, virtio.InputEvent{Type: 2, Code: 8, Value: int32(int8(b[7]))})
		}
		return s.pointer(m, ev, b[5])
	case 4:
		for code, down := range s.keys {
			if down {
				if err := s.key(m, byte(code), 0); err != nil {
					return err
				}
			}
		}
		if m.Pointer.IsTouchscreen() {
			return s.touch(m, 0, 0, 0)
		}
		return s.pointer(m, nil, 0)
	}
	return nil
}

// Linux 单点触控约定 BTN_TOUCH 在同一帧的坐标之前。未按下时不发送悬停事件。
func (s *inputState) touch(m *machine.Machine, down byte, x, y uint16) error {
	var events []virtio.InputEvent
	if down != s.buttons {
		events = append(events, virtio.InputEvent{Type: 1, Code: 330, Value: int32(down)})
	}
	if down != 0 {
		events = append(events, virtio.InputEvent{Type: 3, Code: 0, Value: int32(x)},
			virtio.InputEvent{Type: 3, Code: 1, Value: int32(y)})
	}
	if err := m.Pointer.Send(&m.RAM, events...); err != nil {
		return err
	}
	s.buttons = down
	return nil
}

func (s *inputState) key(m *machine.Machine, code, value byte) error {
	if s.keys[code] == (value != 0) {
		return nil
	}
	if err := m.Keyboard.Send(&m.RAM, virtio.InputEvent{Type: 1, Code: uint16(code), Value: int32(value)}); err != nil {
		return err
	}
	s.keys[code] = value != 0
	return nil
}

func (s *inputState) pointer(m *machine.Machine, events []virtio.InputEvent, buttons byte) error {
	for i := range 5 {
		if (buttons^s.buttons)&(1<<i) != 0 {
			events = append(events, virtio.InputEvent{Type: 1, Code: uint16(272 + i), Value: int32(buttons >> i & 1)})
		}
	}
	if err := m.Pointer.Send(&m.RAM, events...); err != nil {
		return err
	}
	s.buttons = buttons
	return nil
}
