package virtio

import (
	"fmt"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const (
	pcmInfo = 0x100 + iota
	pcmSetParams
	pcmPrepare
	pcmRelease
	pcmStart
	pcmStop
)

const (
	sndOK = 0x8000 + iota
	sndBadMessage
	sndUnsupported
	sndIOError
)

const (
	pcmS16   = 5
	hostRate = 48000
)

// 下标是 VirtIO Sound 的采样率编号。浏览器端始终使用 48 kHz 双声道。
var pcmRates = [...]int{0, 8000, 11025, 16000, 22050, 32000, 44100, hostRate}

type pcmStream struct {
	state, period  uint32
	next           time.Time
	rate, channels int
	phase          int
	previous       [2]int
}

// Sound 使用 16 位有符号小端 PCM，配置麦克风后才向客机提供采集流。
type Sound struct {
	Device
	streams []pcmStream
}

func NewSound(microphone bool) *Sound {
	n := 1
	if microphone {
		n++
	}
	s := &Sound{streams: make([]pcmStream, n)}
	s.id = 25
	le.PutUint32(s.config[4:], uint32(n))
	// 控制、事件、播放、采集。没有可插拔插孔，播放和采集由 Poll 按时钟推进。
	s.initQueues(control(24, 4, s.command), nil, nil, nil)
	s.reset = func() { clear(s.streams) }
	return s
}

func (s *Sound) HasMicrophone() bool { return s != nil && len(s.streams) == 2 }

func sndStatus(code uint32) []byte { return le.AppendUint32(nil, code) }

func (s *Sound) command(ram *memory.RAM, cmd []byte) ([]byte, error) {
	if len(cmd) < 8 {
		return sndStatus(sndBadMessage), nil
	}
	op, id := le.Uint32(cmd), le.Uint32(cmd[4:])
	if op < pcmInfo || op > pcmStop {
		return sndStatus(sndUnsupported), nil
	}
	if id >= uint32(len(s.streams)) {
		return sndStatus(sndBadMessage), nil
	}
	if op == pcmInfo {
		if len(cmd) != 16 || le.Uint32(cmd[12:]) != 32 {
			return sndStatus(sndBadMessage), nil
		}
		count := le.Uint32(cmd[8:])
		if count == 0 || count > uint32(len(s.streams))-id {
			return sndStatus(sndBadMessage), nil
		}
		reply := make([]byte, 4+count*32)
		le.PutUint32(reply, sndOK)
		for i := range count {
			info := reply[4+i*32:]
			// hda_fn_nid 保持 0，让 ALSA 将播放和采集都映射到 hw:0,0。
			le.PutUint64(info[8:], 1<<pcmS16)
			le.PutUint64(info[16:], 1<<len(pcmRates)-2) // 编号 1 到 7
			info[24], info[25], info[26] = byte(id+i), 1, 2
		}
		return reply, nil
	}

	p := &s.streams[id]
	switch op {
	case pcmSetParams:
		if len(cmd) != 24 || p.state == pcmStart || p.state == pcmStop {
			return sndStatus(sndBadMessage), nil
		}
		ch, rateID := int(cmd[20]), int(cmd[22])
		if le.Uint32(cmd[16:]) != 0 || ch < 1 || ch > 2 || cmd[21] != pcmS16 || rateID == 0 || rateID >= len(pcmRates) {
			return sndStatus(sndUnsupported), nil
		}
		rate := pcmRates[rateID]
		total, period := le.Uint32(cmd[8:]), le.Uint32(cmd[12:])
		if period == 0 || period > uint32(rate*ch*2) || period%uint32(ch*2) != 0 || total < period || total%period != 0 {
			return sndStatus(sndBadMessage), nil
		}
		p.period, p.rate, p.channels = period, rate, ch
	case pcmPrepare:
		if p.period == 0 || p.state == pcmStart || p.state == pcmStop {
			return sndStatus(sndBadMessage), nil
		}
		p.phase, p.previous = 0, [2]int{}
	case pcmStart:
		if p.state != pcmPrepare && p.state != pcmStop {
			return sndStatus(sndBadMessage), nil
		}
	case pcmStop:
		if p.state != pcmStart {
			return sndStatus(sndBadMessage), nil
		}
	case pcmRelease:
		if p.state != pcmPrepare && p.state != pcmStop {
			return sndStatus(sndBadMessage), nil
		}
		// 先归还驱动预提交的所有缓冲，再确认 RELEASE，否则 ALSA 会一直等。
		if err := s.process(ram, id, maxQueue, nil); err != nil {
			return nil, err
		}
	}
	p.state, p.next = op, time.Time{}
	return sndStatus(sndOK), nil
}

// Poll 在两轮执行之间调用。通知队列时立即完成所有音频请求会让客机误判播放进度。
// 宿主回调不能阻塞。未连接麦克风时 capture 可传 nil，客机收到静音。
func (s *Sound) Poll(ram *memory.RAM, now time.Time, play, capture func([]byte)) error {
	if !s.dmaEnabled() || s.regs.interrupt&irqUsed != 0 {
		return nil
	}
	for id := range s.streams {
		p := &s.streams[id]
		if p.state != pcmStart {
			continue
		}
		interval := time.Duration(p.period) * time.Second / time.Duration(p.rate*p.channels*2)
		if p.next.IsZero() {
			p.next = now.Add(interval)
		}
		if now.Before(p.next) {
			continue
		}
		// ALSA 的硬件指针按环形缓冲区大小取模。客机繁忙时一次归还整圈会让它
		// 看不到进度。每流一次只完成一个周期，等待驱动应答，再继续推进。
		if now.Sub(p.next) >= interval {
			p.next = now
		}
		p.next = p.next.Add(interval)
		callback := play
		if id == 1 {
			callback = capture
		}
		if err := s.process(ram, uint32(id), 1, callback); err != nil {
			return err
		}
	}
	return nil
}

func (s *Sound) process(ram *memory.RAM, id uint32, count int, audio func([]byte)) error {
	queue := 2 + id
	if !s.regs.queues[queue].ready {
		return nil
	}
	p := &s.streams[id]
	period := uint64(p.period)
	return s.consume(ram, queue, count, func(t *transfer) error {
		in, out, err := t.chain.split()
		if err != nil {
			return err
		}
		// 请求以 stream_id 开头，响应以 status、latency_bytes 两个字段结尾。
		n := out.size()
		if n < 8 || n > period+8 || id == 0 && n != 8 {
			return fmt.Errorf("无效的 PCM 响应缓冲区长度 %d", n)
		}
		reply := make([]byte, n)
		status := uint32(sndIOError)
		limit := period + 4
		if id == 1 {
			limit = 4 // 录音请求只含 stream_id，数据由设备写入
		}
		cmd, err := in.read(limit)
		if err == nil && len(cmd) >= 4 && le.Uint32(cmd) == id {
			samples := cmd[4:]
			if id == 1 {
				samples = reply[: n-8 : n-8]
			}
			if len(samples) != 0 && len(samples)%(2*p.channels) == 0 {
				if audio != nil {
					p.transfer(samples, id == 1, audio)
				}
				status = sndOK
			}
		}
		le.PutUint32(reply[n-8:], status)
		return out.write(reply)
	})
}

// 客机的一个采样帧对应一个或多个浏览器帧。跨周期保留余数，避免 44.1 kHz 等速率逐渐偏移。
func (p *pcmStream) transfer(guest []byte, capture bool, audio func([]byte)) {
	if p.rate == hostRate && p.channels == 2 {
		audio(guest)
		return
	}
	frame := p.channels * 2
	host := make([]byte, (len(guest)/frame*hostRate+p.phase)/p.rate*4)
	if capture {
		audio(host)
	}
	read := func(b []byte) int { return int(int16(le.Uint16(b))) }
	j := 0
	for i := 0; i < len(guest); i += frame {
		p.phase += hostRate
		if capture {
			// 对覆盖的输入取平均，单声道再混合左右声道。
			n := p.phase / p.rate
			p.phase %= p.rate
			left, right := 0, 0
			for range n {
				left += read(host[j:])
				right += read(host[j+2:])
				j += 4
			}
			if p.channels == 1 {
				left = (left + right) / 2
			} else {
				le.PutUint16(guest[i+2:], uint16(right/n))
			}
			le.PutUint16(guest[i:], uint16(left/n))
			continue
		}
		// 播放用线性插值。单声道时两个下标都指向同一采样值。
		current := [2]int{read(guest[i:]), read(guest[i+frame-2:])}
		for p.phase >= p.rate {
			p.phase -= p.rate
			for c, sample := range current {
				value := (p.previous[c]*p.phase + sample*(hostRate-p.phase)) / hostRate
				le.PutUint16(host[j:], uint16(value))
				j += 2
			}
		}
		p.previous = current
	}
	if !capture {
		audio(host)
	}
}
