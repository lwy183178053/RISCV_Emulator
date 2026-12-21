package display

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// 每个窗口有自己的有界缓冲，窗口关闭或换页时不把旧输入交给下个窗口。
type viewer struct {
	cancel  context.CancelFunc
	events  chan []byte
	frames  chan *image.RGBA
	spare   atomic.Pointer[image.RGBA]
	ready   atomic.Bool
	redraw  atomic.Bool
	speaker atomic.Bool
	audio   chan []byte
	mu      sync.Mutex
	record  bool
	mic     []byte
}

func newViewer(cancel context.CancelFunc) *viewer {
	v := &viewer{cancel: cancel, events: make(chan []byte, 64), frames: make(chan *image.RGBA, 1), audio: make(chan []byte, 4)}
	v.ready.Store(true)
	return v
}

var le = binary.LittleEndian

// 浏览器先声明是否启用扬声器或麦克风。只能在机器配置允许采集时接收音频。
func (v *viewer) receive(ctx context.Context, b []byte, microphone bool) bool {
	if len(b) == 0 {
		return false
	}
	switch {
	case b[0] == 1 && len(b) == 1:
		v.ready.Store(true) // 上一帧已显示，可以继续
	case b[0] == 7 && len(b) == 1:
		v.redraw.Store(true) // 浏览器重建了纹理，下一帧不能只发变化行。
		v.ready.Store(true)
	case b[0] == 2 && len(b) == 3 && b[1] > 0 && b[1] < 128 && b[2] <= 1,
		b[0] == 3 && len(b) == 8 && le.Uint16(b[1:]) <= 32767 && le.Uint16(b[3:]) <= 32767 && b[5] < 32,
		b[0] == 4 && len(b) == 1:
		select {
		case v.events <- b:
		case <-ctx.Done():
			return false
		}
	case b[0] == 5 && microphone && len(b) >= 6 && (len(b)-2)%4 == 0:
		v.mu.Lock()
		if v.record {
			const limit = 48000 * 4 / 10 // 最多保留最近 100 ms
			v.mic = append(v.mic, b[2:]...)
			if len(v.mic) > limit {
				v.mic = v.mic[len(v.mic)-limit:]
			}
		}
		v.mu.Unlock()
	case b[0] == 6 && len(b) == 3 && b[1] <= 1 && b[2] <= 1 && (b[2] == 0 || microphone):
		v.speaker.Store(b[1] == 1)
		v.mu.Lock()
		v.record = b[2] == 1
		if !v.record {
			v.mic = nil
		}
		v.mu.Unlock()
	default:
		return false
	}
	return true
}

func (v *viewer) play(b []byte) {
	if v != nil && v.speaker.Load() {
		select {
		case v.audio <- b:
		default:
		}
	}
}

func (v *viewer) capture(b []byte) {
	if v != nil {
		v.mu.Lock()
		n := copy(b, v.mic)
		v.mic = v.mic[n:]
		v.mu.Unlock()
	}
}

func (v *viewer) send(ctx context.Context, conn *websocket.Conn, hello []byte) {
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		return
	}
	var prev *image.RGBA
	for {
		select {
		case <-ctx.Done():
			return
		case pcm := <-v.audio:
			if v.speaker.Load() && !write(ctx, conn, []byte{2, 0}, pcm) {
				return
			}
		case frame := <-v.frames:
			if v.redraw.Swap(false) {
				prev = nil
			}
			top, pixels := changedRows(prev, frame)
			v.spare.Store(prev) // 旧帧已比较完毕，后续发送只读取新帧。
			prev = frame
			if len(pixels) == 0 {
				v.ready.Store(true)
				continue
			}
			var hdr [7]byte
			hdr[0] = 1
			le.PutUint16(hdr[1:], uint16(frame.Rect.Dx()))
			le.PutUint16(hdr[3:], uint16(frame.Rect.Dy()))
			le.PutUint16(hdr[5:], uint16(top))
			if !write(ctx, conn, hdr[:], pixels) {
				return
			}
		}
	}
}

// 行首、行尾不变时只送中间连续的有变化部分。原始像素可直接上传到浏览器纹理。
func changedRows(prev, frame *image.RGBA) (int, []byte) {
	if prev == nil || prev.Rect != frame.Rect {
		return 0, frame.Pix
	}
	a, b, stride := prev.Pix, frame.Pix, frame.Stride
	start, end := 0, len(b)
	for start < end && bytes.Equal(a[start:start+stride], b[start:start+stride]) {
		start += stride
	}
	for end > start && bytes.Equal(a[end-stride:end], b[end-stride:end]) {
		end -= stride
	}
	return start / stride, b[start:end]
}

// 分别写消息头和内容，避免为整幅画面再分配一次内存。
func write(ctx context.Context, conn *websocket.Conn, header, data []byte) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	w, err := conn.Writer(ctx, websocket.MessageBinary)
	if err != nil {
		return false
	}
	if _, err = w.Write(header); err == nil {
		_, err = w.Write(data)
	}
	return w.Close() == nil && err == nil
}
