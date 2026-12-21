package virtio

import (
	"bytes"
	"testing"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// 让控制命令、帧缓冲和音频队列共用一页，覆盖嵌套 DMA 的锁顺序。
func mediaCommand(t *testing.T, ram *memory.RAM, d *Device, want uint32, words ...uint32) []byte {
	t.Helper()
	cmd := ram.Data[128:128]
	for _, word := range words {
		cmd = le.AppendUint32(cmd, word)
	}
	q := testQueue(t, ram, 0, 4, descriptor{128, uint32(len(cmd)), 1, 1}, descriptor{256, 1056, 2, 0})
	d.regs.queues[0], d.regs.status = q, driverOK
	if _, err := d.Access(ram, 0x50, 4, 0, true); err != nil {
		t.Fatal(err)
	}
	n := le.Uint32(ram.Data[q.used+8:])
	reply := ram.Data[256 : 256+n]
	if n < 4 || le.Uint32(reply) != want || !d.Interrupt() {
		t.Fatalf("命令 %#x 响应 %x，期望 %#x 和完成中断", words[0], reply, want)
	}
	return reply
}

func TestGPU(t *testing.T) {
	ram := memory.New(0, 4096, true)
	g := NewGPU(800, 600, 0, 96)
	for _, reg := range []uint64{0xb0, 0xb4} {
		if v, _ := g.Access(&ram, reg, 4, 0, false); v != 0xffffffff {
			t.Fatal("未提供共享内存时 SHM_LEN 必须全为 1")
		}
	}
	cmd := func(op, want uint32, args ...uint32) []byte {
		return mediaCommand(t, &ram, &g.Device, want, append([]uint32{op, 1, 42, 0, 0, 0}, args...)...)
	}
	info := cmd(0x100, gpuDisplayInfo)
	if len(info) != 408 || le.Uint64(info[8:]) != 42 || le.Uint32(info[32:]) != 800 || le.Uint32(info[36:]) != 600 || info[40] != 1 {
		t.Fatal("输出分辨率或 fence_id 错误")
	}
	cmd(0x10a, gpuBadParam, 0, 0) // 未协商 EDID
	g.regs.driver[0] = gpuFeatureEDID
	cmd(0x10a, gpuBadParam, 0)
	cmd(0x10a, gpuBadScanout, 1, 0)
	reply := cmd(0x10a, gpuEDID, 0, 0)
	if len(reply) != 1056 || le.Uint64(reply[8:]) != 42 || le.Uint64(reply[24:]) != 128 ||
		!bytes.Equal(reply[32:160], g.edid) || !bytes.Equal(reply[160:], make([]byte, 896)) {
		t.Fatal("EDID 长度、完成标记或填充错误")
	}
	cmd(0x101, gpuBadParam, 1, 2, 1<<31, 2)
	cmd(0x101, gpuOK, 1, 2, 3, 2)
	cmd(0x106, gpuBadParam, 1, 1, ^uint32(0), ^uint32(0), 24, 0)
	cmd(0x106, gpuOK, 1, 2, 900, 0, 7, 0, 1024, 0, 17, 0)
	// 源像素跨两个不相邻缓冲区，目标只更新右侧两列。
	copy(ram.Data[904:], []byte{3, 2, 1})
	copy(ram.Data[1024:], []byte{0, 6, 5, 4, 0, 0, 0, 0, 0, 9, 8, 7, 0, 12, 11, 10, 0})
	cmd(0x105, gpuBadParam, 1, 0, 2, 2, ^uint32(0), ^uint32(0), 1, 0)
	cmd(0x105, gpuOK, 1, 0, 2, 2, 4, 0, 1, 0)
	cmd(0x103, gpuBadParam, ^uint32(0), 0, 2, 2, 0, 1)
	cmd(0x103, gpuOK, 1, 0, 2, 2, 0, 1)
	cmd(0x104, gpuOK, 1, 0, 2, 2, 1, 0)
	frame := g.Frame(nil, false)
	want := []byte{1, 2, 3, 255, 4, 5, 6, 255, 7, 8, 9, 255, 10, 11, 12, 255}
	if frame == nil || !bytes.Equal(frame.Pix, want) || g.Frame(frame, false) != nil {
		t.Fatal("局部刷新或像素顺序错误")
	}
	cmd(0x101, gpuOK, 2, 2, 64, 64)
	cursor := g.resources[2]
	cursor.Pix[cursor.PixOffset(1, 1)+2], cursor.Pix[cursor.PixOffset(1, 1)+3] = 255, 255
	cursor.convert(cursor.Pix)
	le.PutUint32(ram.Data[128:], 0x300)
	clear(ram.Data[132:184])
	ram.Data[168], ram.Data[172], ram.Data[176] = 2, 1, 1
	g.regs.queues[1] = testQueue(t, &ram, 0, 2, descriptor{128, 56, 0, 0})
	_, err := g.Access(&ram, 0x50, 4, 1, true)
	if f := g.Frame(nil, false); err != nil || f == nil || f.Pix[0] != 255 || f.Pix[4] != 4 || frame.Pix[0] != 1 {
		t.Fatal("光标热点或独立快照错误", err)
	}
	if f := g.Frame(frame, true); f != frame || f.Pix[0] != 255 {
		t.Fatal("相同分辨率应复用缓冲并重绘光标")
	}
	cmd(0x107, gpuOK, 1, 0)
	cmd(0x102, gpuOK, 1, 0)
	cmd(0x102, gpuOK, 2, 0)
	if f := g.Frame(frame, false); g.allocated != 0 || f == frame || f.Rect.Size() != g.mode || f.Pix[0] != 0 {
		t.Fatal("移除资源后应清屏并回收内存")
	}
}

func TestMonitorEDID(t *testing.T) {
	for _, c := range []struct{ w, h, hz, dpi int }{
		{1280, 720, 0, 96}, {320, 200, 1, 96}, {360, 640, 15, 160},
		{480, 800, 24, 240}, {641, 481, 120, 96}, {3840, 2160, 60, 96}, {4095, 4095, 30, 96},
	} {
		g := NewGPU(c.w, c.h, c.hz, c.dpi)
		e := g.edid
		if g.features&gpuFeatureEDID == 0 || len(e) != 128 || le.Uint64(e) != 0x00ffffffffffff00 || e[126] != 0 {
			t.Fatalf("%+v 缺少 EDID 基础块", c)
		}
		var sum byte
		for _, b := range e {
			sum += b
		}
		// 按 DRM 读回详细时序，检查高四位、毫米尺寸和实际刷新率。
		d := e[54:72]
		pair := func(i int) (int, int) {
			return int(d[i]) | int(d[i+2]>>4)<<8, int(d[i+1]) | int(d[i+2]&15)<<8
		}
		w, hb := pair(2)
		h, vb := pair(5)
		mw, mh := pair(12)
		hz := c.hz
		if hz == 0 {
			hz = 60
		}
		clock := int(le.Uint16(d)) * 10000
		if sum != 0 || w != c.w || h != c.h || mw == 0 || mh == 0 || clock < 10000000 || clock != (w+hb)*(h+vb)*hz {
			t.Fatalf("%+v 时序或校验和错误，详细时序 %x", c, d)
		}
	}
	for _, g := range []*GPU{NewGPU(4096, 512, 15, 96), NewGPU(640, 4096, 30, 96), NewGPU(3840, 2160, 120, 96)} {
		if g.features&gpuFeatureEDID != 0 || g.edid != nil {
			t.Fatal("EDID 无法编码时不应声明该特性")
		}
	}
}

func TestInput(t *testing.T) {
	ram := memory.New(0, 1024, false)
	p := NewPointer()
	p.regs.status = driverOK
	p.Access(&ram, 0x101, 1, 1, true) // 先写 subsel
	p.Access(&ram, 0x100, 1, 0x12, true)
	if maximum, _ := p.Access(&ram, 0x10c, 4, 0, false); maximum != 32767 || p.config[2] != 20 {
		t.Fatal("绝对坐标范围错误")
	}
	p.Access(&ram, 0x101, 1, 2, true)
	if p.config[2] != 0 {
		t.Fatal("未支持的轴必须返回空配置")
	}
	q := testQueue(t, &ram, 0, 4, descriptor{256, 8, 2, 0}, descriptor{264, 8, 2, 0}, descriptor{272, 8, 2, 0})
	p.regs.queues[0] = q
	events := []InputEvent{{3, 0, 120}, {2, 8, -1}}
	if err := p.Send(&ram, events...); err != ErrInputBusy || p.Interrupt() {
		t.Fatal("缓冲不足时应保留整组等待重试", err)
	}
	ram.Data[q.avail+2], ram.Data[q.avail+6], ram.Data[q.avail+8] = 3, 1, 2
	ram.Data[272] = 1
	if err := p.Send(&ram, events...); err != nil || !p.Interrupt() || ram.Data[q.used+2] != 3 ||
		le.Uint32(ram.Data[260:]) != 120 || le.Uint32(ram.Data[268:]) != ^uint32(0) || le.Uint64(ram.Data[272:]) != 0 {
		t.Fatal("输入事件或 SYN_REPORT 错误", err)
	}
}

func TestTouchscreen(t *testing.T) {
	p := NewTouchscreen()
	config := func(sel, sub byte) []byte {
		t.Helper()
		if !p.selectConfig(0, 2, uint32(sub)<<8|uint32(sel)) {
			t.Fatal("触屏配置不可读")
		}
		return p.config[8 : 8+p.config[2]]
	}
	if !bytes.Equal(config(0x10, 0), []byte{2}) || !bytes.Equal(config(0x11, 3), []byte{3}) ||
		len(config(0x11, 2)) != 0 || le.Uint32(config(0x12, 1)[4:]) != 32767 {
		t.Fatal("触屏应声明直接触控和两条绝对坐标轴，不声明滚轮")
	}
	keys := make([]byte, 42)
	keys[41] = 1 << 2
	if !bytes.Equal(config(0x11, 1), keys) {
		t.Fatal("触屏只能报告 BTN_TOUCH")
	}
}

func TestSound(t *testing.T) {
	ram := memory.New(0, 4096, true)
	if NewSound(false).config[4] != 1 {
		t.Fatal("默认不能向客机提供麦克风")
	}
	s := NewSound(true)
	cmd := func(want uint32, args ...uint32) []byte { return mediaCommand(t, &ram, &s.Device, want, args...) }
	info := cmd(sndOK, pcmInfo, 0, 2, 32)
	if len(info) != 68 || info[28] != 0 || info[60] != 1 || info[12] != 1<<5 || le.Uint64(info[20:]) != 0xfe || info[29] != 1 || info[30] != 2 {
		t.Fatal("声卡格式错误")
	}
	cmd(sndBadMessage, pcmInfo, 1, ^uint32(0), 32)
	cmd(sndBadMessage, pcmStart, 0)
	for _, format := range []uint32{0x070500, 0x070503, 0x000501, 0x080501, 0x070401} {
		cmd(sndUnsupported, pcmSetParams, 1, 384, 192, 0, format)
	}
	cmd(sndBadMessage, pcmSetParams, 1, 384, 2, 0, 0x070502)
	cmd(sndOK, pcmSetParams, 1, 384, 192, 0, 0x030501)
	for id := range uint32(2) {
		cmd(sndOK, pcmSetParams, id, 384, 192, 0, 0x070502)
		cmd(sndOK, pcmPrepare, id)
		cmd(sndOK, pcmStart, id)
	}
	tx := testQueue(t, &ram, 1024, 4, descriptor{1152, 4, 1, 1}, descriptor{1156, 192, 1, 2}, descriptor{1348, 8, 2, 0})
	rx := testQueue(t, &ram, 2048, 4, descriptor{2176, 4, 1, 1}, descriptor{2180, 192, 3, 2}, descriptor{2372, 8, 2, 0})
	s.regs.queues[2], s.regs.queues[3] = tx, rx
	ram.Data[1156], ram.Data[2176] = 42, 1
	s.Access(&ram, 0x64, 4, irqUsed, true)
	var played []byte
	now := time.Now()
	poll := func(elapsed time.Duration) {
		t.Helper()
		if err := s.Poll(&ram, now.Add(elapsed), func(b []byte) { played = b }, func(b []byte) { b[0] = 37 }); err != nil {
			t.Fatal(err)
		}
	}
	poll(0)
	poll(time.Millisecond - 1)
	if s.Interrupt() {
		t.Fatal("音频周期未到就完成了请求")
	}
	poll(time.Millisecond)
	ram.Data[1156] = 0
	if !s.Interrupt() || len(played) != 192 || played[0] != 42 || ram.Data[2180] != 37 ||
		le.Uint32(ram.Data[tx.used+8:]) != 8 || le.Uint32(ram.Data[rx.used+8:]) != 200 || le.Uint32(ram.Data[2372:]) != sndOK {
		t.Fatal("PCM 内容、长度或状态错误")
	}
	// 暂停后不能一次归还全部周期，否则 Linux 的 hw_ptr 会回到原位置。
	ram.Data[tx.avail+2] = 4
	poll(time.Second)
	if ram.Data[tx.used+2] != 1 {
		t.Fatal("上一轮中断尚未应答")
	}
	s.Access(&ram, 0x64, 4, irqUsed, true)
	poll(time.Second)
	s.Access(&ram, 0x64, 4, irqUsed, true)
	poll(time.Second)
	if ram.Data[tx.used+2] != 2 {
		t.Fatal("一次补发了多个 PCM 周期")
	}
	cmd(sndOK, pcmStop, 0)
	cmd(sndBadMessage, pcmPrepare, 0)
	cmd(sndOK, pcmRelease, 0)
	if ram.Data[tx.used+2] != 4 {
		t.Fatal("释放流时必须归还未播放的缓冲区")
	}
	cmd(sndOK, pcmPrepare, 0)
	s.Access(&ram, 0x70, 4, 0, true)
	if s.Interrupt() || s.streams[1].state != 0 {
		t.Fatal("声卡复位应停止全部流")
	}
}

func TestSoundRates(t *testing.T) {
	for _, rate := range pcmRates[1:] {
		for channels := 1; channels <= 2; channels++ {
			p := pcmStream{rate: rate, channels: channels}
			// 故意在与采样率不整除的位置切开，跨周期不能增减帧或改变波形。
			guest := make([]byte, rate/25*channels*2)
			for i := range guest {
				guest[i] = byte(i)
			}
			var want, got []byte
			full := p
			full.transfer(guest, false, func(b []byte) { want = b })
			for rest := guest; len(rest) != 0; {
				n := min(len(rest), 37*channels*2)
				p.transfer(rest[:n], false, func(b []byte) { got = append(got, b...) })
				rest = rest[n:]
			}
			if len(got) != hostRate/25*4 || !bytes.Equal(got, want) {
				t.Fatalf("%d Hz %d 声道播放跨周期不连续，得到 %d 字节", rate, channels, len(got))
			}
			p.transfer(guest, true, func(b []byte) {
				for i := 0; i < len(b); i += 4 {
					le.PutUint16(b[i:], 65536-3000)
					le.PutUint16(b[i+2:], 1000)
				}
			})
			frame := []byte{0x48, 0xf4, 0xe8, 0x03} // -3000 和 1000
			if channels == 1 {
				frame = []byte{0x18, 0xfc} // 平均值 -1000
			}
			if !bytes.Equal(guest, bytes.Repeat(frame, rate/25)) {
				t.Fatalf("%d Hz %d 声道采集混音错误", rate, channels)
			}
		}
	}
}
