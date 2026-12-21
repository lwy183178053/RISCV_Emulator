// Package display 通过本机浏览器显示画面并连接键鼠和声卡。
package display

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
)

//go:embed index.html console.css console.js microphone.js
var files embed.FS

type Console struct {
	m          *machine.Machine
	server     *http.Server
	path       string
	microphone bool
	hello      []byte
	current    atomic.Pointer[viewer]
	mu         sync.Mutex
	closed     bool
	sessions   sync.WaitGroup

	// 只有主板执行线程调用 Poll，网络线程只交换独立的数据副本。
	active   *viewer
	input    inputState
	interval time.Duration
	next     time.Time
	hasFrame bool
	audioNow time.Time
	lastTick uint64
}

func Open(m *machine.Machine, refreshHz int, renderer string) (*Console, error) {
	if m.GPU == nil && m.Sound == nil {
		return nil, nil
	}
	if refreshHz <= 0 {
		refreshHz = 30
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &Console{
		m:          m,
		path:       "/" + rand.Text() + "/",
		interval:   time.Second / time.Duration(min(refreshHz, 120)),
		microphone: m.Sound.HasMicrophone(),
	}
	c.hello, _ = json.Marshal(map[string]any{
		"model": m.Model, "screen": m.GPU != nil, "touchscreen": m.Pointer.IsTouchscreen(),
		"sound": m.Sound != nil, "microphone": c.microphone, "renderer": renderer,
	})
	c.server = &http.Server{
		Addr: listener.Addr().String(), Handler: c,
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192,
	}
	c.sessions.Go(func() { _ = c.server.Serve(listener) })
	fmt.Printf("本机控制台 %s\r\n", c.URL())
	return c, nil
}

func (c *Console) URL() string { return "http://" + c.server.Addr + c.path }

func (c *Console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := c.server.Addr
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	file, ok := strings.CutPrefix(r.URL.Path, c.path)
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	// 只接受本机的本次会话。WebSocket 升级还必须携带相同的 Origin。
	if err != nil || !addr.Addr().IsLoopback() || r.Host != host || r.Method != http.MethodGet || !ok ||
		(site != "" && site != "same-origin" && site != "none") || len(r.Header.Values("Origin")) > 1 ||
		(origin != "" || file == "stream") && origin != "http://"+host {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; worker-src 'self'; connect-src 'self' ws://"+host+"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	policy := "microphone=(), camera=()"
	if c.microphone {
		policy = "microphone=(self), camera=()"
	}
	h.Set("Permissions-Policy", policy)
	switch file {
	case "stream":
		c.connect(w, r)
		return
	case "":
		file = "index.html"
		h.Set("Content-Type", "text/html; charset=utf-8")
	case "console.css":
		h.Set("Content-Type", "text/css")
	case "console.js", "microphone.js":
		h.Set("Content-Type", "text/javascript; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	data, _ := files.ReadFile(file)
	_, _ = w.Write(data)
}

func (c *Console) connect(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(context.Background())
	v := newViewer(cancel)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		cancel()
		conn.CloseNow()
		return
	}
	c.sessions.Add(1)
	defer c.sessions.Done()
	defer conn.CloseNow()
	prev := c.current.Swap(v)
	c.mu.Unlock()
	if prev != nil {
		prev.cancel()
	}
	defer c.current.CompareAndSwap(v, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		v.send(ctx, conn, c.hello)
	}()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || !v.receive(ctx, data, c.microphone) {
			break
		}
	}
	cancel()
	<-done
}

func (c *Console) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	if v := c.current.Load(); v != nil {
		v.cancel() // http.Server.Close 不会关闭已经升级的 WebSocket
	}
	c.mu.Unlock()
	_ = c.server.Close()
	c.sessions.Wait()
}

// 客机满载时虚拟时间可能慢很多。声卡跟随 CLINT 的纳秒计时，避免 ALSA 还没
// 获得运行机会就耗尽一整圈缓冲。客机快进时以宿主实时播放速度为上限。
func (c *Console) audioTime(now time.Time) time.Time {
	tick := c.m.CLINT.MTime
	elapsed := time.Duration(tick - c.lastTick)
	c.lastTick = tick
	if c.audioNow.IsZero() || elapsed < 0 || elapsed > now.Sub(c.audioNow) {
		c.audioNow = now
	} else {
		c.audioNow = c.audioNow.Add(elapsed)
	}
	return c.audioNow
}

// Poll 在所有 hart 暂停时运行，即使浏览器未打开也要按时完成音频请求。
func (c *Console) Poll() error {
	if c == nil {
		return nil
	}
	m, v := c.m, c.current.Load()
	if v != c.active {
		c.input.pending = []byte{4} // 新窗口或断线，先释放之前按着的键和鼠标
		c.active, c.next = v, time.Time{}
	}
	now := time.Now()
	if m.Sound != nil {
		if err := m.Sound.Poll(&m.RAM, c.audioTime(now), v.play, v.capture); err != nil {
			return err
		}
	}
	if m.GPU == nil {
		return nil
	}
	if v != nil && !now.Before(c.next) && v.ready.Load() {
		first := c.next.IsZero()
		c.next = now.Add(c.interval)
		force := c.hasFrame && (first || v.redraw.Load())
		if frame := m.GPU.Frame(v.spare.Load(), force); frame != nil {
			c.hasFrame = true
			v.spare.Store(nil)
			v.ready.Store(false)
			select {
			case v.frames <- frame:
			default:
				v.ready.Store(true)
			}
		}
	}
	return c.input.poll(m, v)
}
