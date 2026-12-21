package virtio

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// Cuttlefish 将多个独立外设分配给 /dev/hvc0 ... /dev/hvc19。
// 未接线的端口只接收客机写入，保留编号供对应的 HAL 打开。
const MaxConsolePorts = 20

func NewConsole(ports int, androidSensors bool) *Device {
	const (
		deviceReady = 0
		portAdd     = 1
		portReady   = 3
		consolePort = 4
		portOpen    = 6
	)
	d := &Device{id: 3, features: 1 << 1} // VIRTIO_CONSOLE_F_MULTIPORT
	le.PutUint32(d.config[4:], uint32(ports))
	// 队列 0、1 属于端口 0，2、3 是控制队列，之后各端口各占两条队列。
	q := make([]request, 2+2*ports)
	for i := 1; i < len(q); i += 2 {
		q[i] = func(*transfer) error { return nil }
	}
	var events [][8]byte
	send := func(port uint32, event uint16) {
		if len(events) >= 3*ports {
			return
		}
		var packet [8]byte
		le.PutUint32(packet[:], port)
		le.PutUint16(packet[4:], event)
		le.PutUint16(packet[6:], 1)
		events = append(events, packet)
	}
	q[3] = func(t *transfer) error {
		msg, err := t.chain.read(8)
		if err != nil || len(msg) != 8 {
			return fmt.Errorf("无效的 VirtIO Console 控制包")
		}
		if le.Uint16(msg[6:]) == 0 {
			return nil
		}
		switch le.Uint16(msg[4:]) {
		case deviceReady:
			for i := range ports {
				send(uint32(i), portAdd)
			}
		case portReady:
			if port := le.Uint32(msg); port < uint32(ports) {
				send(port, consolePort)
				send(port, portOpen)
			}
		}
		return nil
	}
	var sensors sensorService
	if androidSensors && ports >= 20 {
		q[sensorControl+1] = sensors.request
	}
	d.initQueues(q...)
	d.reset = func() {
		events = nil
		sensors = sensorService{}
	}
	d.flush = func(ram *memory.RAM) error {
		if err := sensors.flush(d, ram); err != nil {
			return err
		}
		if len(events) == 0 || !d.regs.queues[2].ready {
			return nil
		}
		return d.consume(ram, 2, len(events), func(t *transfer) error {
			_, out, err := t.chain.split()
			if err != nil {
				return err
			}
			if err := out.write(events[0][:]); err != nil {
				return err
			}
			events = events[1:]
			return nil
		})
	}
	return d
}
