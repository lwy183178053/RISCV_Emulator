package display

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

func TestConsole(t *testing.T) {
	m := machine.New(4096, 1, 1)
	defer m.Close()
	if c, err := Open(m, 0, ""); err != nil || c != nil || c.Poll() != nil {
		t.Fatal("未配置声卡和显卡时不应监听端口", err)
	}
	m.AttachDisplay(4, 3, 0, false)
	m.AttachSound(false)
	c, err := Open(m, 0, "canvas2d")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	host := c.server.Addr
	for _, test := range []struct{ remote, host, path, origin, site string }{
		{"192.0.2.1:1", host, c.path, "", ""},
		{"127.0.0.1:1", "other", c.path, "", ""},
		{"127.0.0.1:1", host, "/", "", ""},
		{"127.0.0.1:1", host, c.path, "", "cross-site"},
		{"127.0.0.1:1", host, c.path + "stream", "", ""},
		{"127.0.0.1:1", host, c.path + "stream", "http://example.org", ""},
	} {
		r := httptest.NewRequest("GET", test.path, nil)
		r.RemoteAddr, r.Host = test.remote, test.host
		r.Header.Set("Origin", test.origin)
		r.Header.Set("Sec-Fetch-Site", test.site)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatal("应拒绝非本机、跨域或缺少凭据的请求")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", c.URL(), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(res.Header.Get("Permissions-Policy"), "microphone=()") {
		t.Fatal("页面未禁止缓存或未禁用麦克风")
	}
	open := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, "ws://"+host+c.path+"stream", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {"http://" + host}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		kind, data, err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageText || !bytes.Contains(data, []byte(`"microphone":false`)) ||
			!bytes.Contains(data, []byte(`"renderer":"canvas2d"`)) {
			t.Fatal("窗口能力声明错误", err)
		}
		return conn
	}
	first := open()
	c.hasFrame = true
	if err := c.Poll(); err != nil {
		t.Fatal(err)
	}
	_, data, err := first.Read(ctx)
	if err != nil || len(data) != 7+48 || !bytes.Equal(data[:7], []byte{1, 4, 0, 3, 0, 0, 0}) {
		t.Fatal("首次连接必须发送完整一帧", err)
	}
	second := open()
	if _, _, err := first.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("新窗口接管后旧连接应断开")
	}
	if err := c.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, again, err := second.Read(ctx); err != nil || !bytes.Equal(data, again) {
		t.Fatal("换窗口后应完整重绘静止画面", err)
	}
	v := c.current.Load()
	if !v.receive(ctx, []byte{7}, false) {
		t.Fatal("应接受浏览器的重绘请求")
	}
	c.next = time.Now()
	if err := c.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, again, err := second.Read(ctx); err != nil || !bytes.Equal(data, again) {
		t.Fatal("浏览器丢失纹理后应重发未变化的行", err)
	}
	c.Close()
	if _, _, err := second.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("关机后不应保留 WebSocket 连接")
	}
}

func TestAudioTime(t *testing.T) {
	m := machine.New(4096, 1, 1)
	defer m.Close()
	c := &Console{m: m}
	start := c.audioTime(time.Now())
	m.CLINT.MTime += uint64(33 * time.Millisecond)
	if dt := c.audioTime(start.Add(time.Second)).Sub(start); dt != 33*time.Millisecond {
		t.Fatal("客机满载时声卡应跟随虚拟时钟", dt)
	}
	m.CLINT.MTime += uint64(2 * time.Second)
	if dt := c.audioTime(start.Add(time.Second)).Sub(start); dt != time.Second {
		t.Fatal("声卡时间不能超过宿主时钟", dt)
	}
}

func TestMediaStream(t *testing.T) {
	a, b := image.NewRGBA(image.Rect(0, 0, 4, 3)), image.NewRGBA(image.Rect(0, 0, 4, 3))
	b.Pix[17] = 7
	if y, row := changedRows(a, b); y != 1 || len(row) != 16 || row[1] != 7 {
		t.Fatal("局部更新的行号或像素错误")
	}
	v := newViewer(nil)
	ctx := t.Context()
	pcm := []byte{5, 0, 1, 2, 3, 4}
	enable := []byte{6, 1, 1}
	if v.receive(ctx, enable, false) || v.receive(ctx, pcm, false) || v.receive(ctx, []byte{2, 128, 1}, false) {
		t.Fatal("配置未允许采集或输入格式错误时必须拒绝")
	}
	v.receive(ctx, pcm, true)
	if len(v.mic) != 0 || !v.receive(ctx, enable, true) || !v.receive(ctx, pcm, true) {
		t.Fatal("麦克风开关无效")
	}
	out := make([]byte, 4)
	v.capture(out)
	if !bytes.Equal(out, pcm[2:]) {
		t.Fatal("PCM 字节序错误")
	}
	v.receive(ctx, pcm, true)
	v.receive(ctx, []byte{6, 1, 0}, true)
	if len(v.mic) != 0 {
		t.Fatal("麦克风关闭后未清空缓冲")
	}
}

func eventQueue(t *testing.T, m *machine.Machine, addr uint64) (avail, used, data []byte) {
	t.Helper()
	base := m.RAM.Base
	for _, reg := range [][2]uint64{{0x38, 16}, {0x80, base}, {0x90, base + 256}, {0xa0, base + 320}, {0x44, 1}, {0x70, 4}} {
		if err := m.Write(addr+reg[0], 4, reg[1]); err != nil {
			t.Fatal(err)
		}
	}
	avail, used, data = m.RAM.Data[256:320], m.RAM.Data[320:512], m.RAM.Data[512:]
	for i := range 16 {
		d := m.RAM.Data[16*i:]
		le.PutUint64(d, base+512+uint64(8*i))
		d[8], d[12] = 8, 2
		avail[4+2*i] = byte(i)
	}
	return
}

func TestReleaseOnDisconnect(t *testing.T) {
	m := machine.New(4096, 1, 1)
	defer m.Close()
	m.AttachDisplay(800, 600, 0, false)
	avail, used, data := eventQueue(t, m, m.Keyboard.Base)
	c := &Console{m: m, active: newViewer(nil)}
	c.input.keys[29] = true
	if err := c.Poll(); err != nil || !c.input.keys[29] {
		t.Fatal("队列暂满时丢失了待释放的按键", err)
	}
	avail[2] = 2
	if err := c.Poll(); err != nil || c.input.keys[29] || used[2] != 2 || data[2] != 29 {
		t.Fatal("有可用描述符后未补发松键事件", err)
	}
}

func TestTouchGestures(t *testing.T) {
	m := machine.New(4096, 1, 1)
	defer m.Close()
	m.AttachDisplay(800, 600, 0, false)
	mouse := m.Pointer
	m.AttachDisplay(800, 600, 0, true)
	if mouse.IsTouchscreen() || !m.Pointer.IsTouchscreen() || m.Pointer.Base != mouse.Base || m.Pointer.IRQ != mouse.IRQ {
		t.Fatal("触屏应替换默认鼠标，保持地址与中断不变")
	}
	avail, used, data := eventQueue(t, m, m.Pointer.Base)
	avail[2] = 16
	var s inputState
	for _, msg := range [][]byte{
		{3, 1, 0, 1, 0, 0, 0, 1},      // 悬停和滚轮不产生触摸
		{3, 2, 0, 3, 0, 1, 0, 0},      // 按下
		{3, 4, 0, 5, 0, 1, 0, 0},      // 滑动
		{3, 4, 0, 5, 0, 0, 0, 0},      // 抬起
		{3, 6, 0, 7, 0, 1, 0, 0}, {4}, // 再按下后失焦
	} {
		if err := s.send(m, msg); err != nil {
			t.Fatal(err)
		}
	}
	want := [][3]uint32{
		{1, 330, 1}, {3, 0, 2}, {3, 1, 3}, {},
		{3, 0, 4}, {3, 1, 5}, {}, {1, 330, 0}, {},
		{1, 330, 1}, {3, 0, 6}, {3, 1, 7}, {}, {1, 330, 0}, {},
	}
	if int(used[2]) != len(want) || s.buttons != 0 {
		t.Fatal("应只产生单点触屏事件并在失焦时松开")
	}
	for i, ev := range want {
		p := data[8*i:]
		got := [3]uint32{uint32(le.Uint16(p)), uint32(le.Uint16(p[2:])), le.Uint32(p[4:])}
		if got != ev {
			t.Fatalf("事件 %d 为 %v，期望 %v", i, got, ev)
		}
	}
}
