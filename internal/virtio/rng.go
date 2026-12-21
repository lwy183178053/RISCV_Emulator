package virtio

import (
	"crypto/rand"
	"fmt"
)

// NewRNG 通过宿主操作系统的随机源为客机补充熵，设备只接受可写缓冲区。
func NewRNG() *Device {
	d := &Device{id: 4}
	d.initQueues(fillRandom)
	return d
}

func fillRandom(t *transfer) error {
	for _, b := range t.chain {
		if !b.write {
			return fmt.Errorf("VirtIO RNG 缓冲区不可写")
		}
	}
	// 协议允许部分填充。限制单次请求，避免大缓冲长时间占住总线。
	n := min(t.chain.size(), 4096)
	if n == 0 {
		return fmt.Errorf("VirtIO RNG 缓冲区为空")
	}
	data := make([]byte, n)
	rand.Read(data)
	return t.chain.write(data)
}
