package virtio

import (
	"image"
	"image/draw"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const (
	gpuFeatureEDID = 1 << 1
	gpuOK          = 0x1100
	gpuDisplayInfo = 0x1101
	gpuEDID        = 0x1104
	gpuError       = 0x1200
	gpuNoMemory    = 0x1201
	gpuBadScanout  = 0x1202
	gpuBadResource = 0x1203
	gpuBadParam    = 0x1205

	gpuMaxBytes = 128 << 20 // 同时限制像素、后备页表和资源数量
	gpuMaxSize  = 4096
	gpuMaxPages = gpuMaxSize * gpuMaxSize * 4 / memory.PageSize
)

// GPU 是一个 VirtIO 2D 显卡。客机分配资源、绑定内存，提交更新，再指定要显示的区域。
type GPU struct {
	Device
	mode      image.Point
	edid      []byte
	resources map[uint32]*gpuResource
	allocated int
	scanout   *gpuResource
	view      image.Rectangle
	cursor    *gpuResource
	pos, hot  image.Point
	dirty     bool
}

type gpuResource struct {
	*image.RGBA
	format  uint32
	backing []gpuPage
}

type gpuPage struct {
	addr uint64
	end  uint64 // 拼接所有分散页后，该段末尾的字节偏移
}

func NewGPU(width, height, hz, dpi int) *GPU {
	if width <= 0 || height <= 0 || width > gpuMaxSize || height > gpuMaxSize {
		width, height = 1280, 720
	}
	g := &GPU{mode: image.Pt(width, height)}
	g.id = 16
	le.PutUint32(g.config[8:], 1) // 一个输出
	g.edid = monitorEDID(width, height, hz, dpi)
	if g.edid != nil {
		g.features = gpuFeatureEDID
	}
	g.configWrite = func(offset uint64, size int, v uint32) bool {
		return offset == 4 && size == 4 // events_clear，固定显示器没有热插拔事件
	}
	g.reset = func() {
		g.dirty = g.dirty || g.scanout != nil
		g.resources = make(map[uint32]*gpuResource)
		g.scanout, g.cursor, g.allocated = nil, nil, 0
	}
	g.reset()
	g.initQueues(control(32+gpuMaxPages*16, 24, g.command), control(56, 0, g.moveCursor))
	return g
}

// monitorEDID 提供一个 EDID 1.4 基础块。超出编码范围时保留原有 GET_DISPLAY_INFO。
func monitorEDID(w, h, hz, dpi int) []byte {
	if hz == 0 {
		hz = 60
	}
	if w < 320 || h < 200 || w > 4095 || h > 4095 || hz < 1 || hz > 120 || dpi <= 0 {
		return nil
	}
	// 将含消隐区的行、列总数对齐到 100，使 10 kHz 单位的像素时钟能精确表示整数刷新率。
	cols, rows := (w+80+99)/100, (h+20+99)/100
	for cols*rows*hz < 1000 { // 小屏低刷新率下扩展消隐区，保证像素时钟至少 10 MHz。
		cols++
		rows++
	}
	clock := cols * rows * hz
	if clock > 65535 {
		return nil
	}

	// Ranchu 根据详细时序中的毫米数计算 DPI，不能留空。
	mm := func(px int) int { return (px*254 + dpi*5) / (dpi * 10) }
	mw, mh := mm(w), mm(h)
	e := [128]byte{
		0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0x36, 0x56, 64, 0,
		17: 36, 1, 4, 0xa0, byte((mw + 5) / 10), byte((mh + 5) / 10), 120, 0x06, // 数字输入、sRGB
		0xee, 0x91, 0xa3, 0x54, 0x4c, 0x99, 0x26, 0x0f, 0x50, 0x54,
		75: 0xfc, 93: 0x10, 111: 0x10, // 显示器名称，两个空描述符
	}
	copy(e[77:], "MyRV64\n      ")
	for i := 38; i < 54; i++ {
		e[i] = 1 // 未使用的标准时序
	}
	// 保留桌面常用的低分辨率模式，避免影响首选模式的排序。
	if w > 640 && h >= 480 {
		e[35] |= 1 << 5 // 640×480@60
	}
	if w > 800 && h >= 600 {
		e[35] |= 1 // 800×600@60
	}
	if w > 1024 && h >= 768 {
		e[36] |= 1 << 3 // 1024×768@60
	}
	// 第一个详细时序描述符即首选模式。每对 12 位数的高四位共用一个字节。
	d := e[54:72]
	pair := func(i, a, b int) {
		d[i], d[i+1], d[i+2] = byte(a), byte(b), byte(a>>8)<<4|byte(b>>8)
	}
	le.PutUint16(d, uint16(clock))
	pair(2, w, cols*100-w)
	pair(5, h, rows*100-h)
	d[8], d[9], d[10], d[17] = 16, 32, 3<<4|5, 0x1a
	pair(12, mw, mh)
	for _, b := range e[:127] {
		e[127] -= b
	}
	return e[:]
}

func (g *GPU) command(ram *memory.RAM, cmd []byte) ([]byte, error) {
	code := uint32(gpuBadParam)
	reply := make([]byte, 24)
	if len(cmd) >= 24 {
		switch le.Uint32(cmd) {
		case 0x100: // GET_DISPLAY_INFO，协议固定预留 16 个输出
			reply = make([]byte, 24+16*24)
			le.PutUint32(reply[32:], uint32(g.mode.X))
			le.PutUint32(reply[36:], uint32(g.mode.Y))
			le.PutUint32(reply[40:], 1)
			code = gpuDisplayInfo
		case 0x10a: // GET_EDID
			if len(cmd) < 32 || g.regs.driver[0]&g.features&gpuFeatureEDID == 0 {
				break
			}
			if le.Uint32(cmd[24:]) != 0 {
				code = gpuBadScanout
				break
			}
			reply = make([]byte, 32+1024)
			le.PutUint32(reply[24:], uint32(len(g.edid)))
			copy(reply[32:], g.edid)
			code = gpuEDID
		default:
			code = g.update(ram, le.Uint32(cmd), cmd[24:])
		}
		// 命令同步完成，响应保留驱动等待的 fence_id 和 ctx_id。
		if le.Uint32(cmd[4:])&1 != 0 {
			reply[4] = 1
			copy(reply[8:20], cmd[8:20])
		}
	}
	le.PutUint32(reply, code)
	return reply, nil
}

func (g *GPU) update(ram *memory.RAM, op uint32, data []byte) uint32 {
	if len(data) < 8 {
		return gpuBadParam
	}
	id := le.Uint32(data)
	switch op {
	case 0x101: // RESOURCE_CREATE_2D
		if len(data) < 16 || id == 0 || g.resources[id] != nil {
			return gpuBadParam
		}
		format, w, h := le.Uint32(data[4:]), le.Uint32(data[8:]), le.Uint32(data[12:])
		switch format {
		case 1, 2, 3, 4, 67, 68, 121, 134:
		default:
			return gpuBadParam
		}
		if w == 0 || h == 0 || w > gpuMaxSize || h > gpuMaxSize {
			return gpuBadParam
		}
		if len(g.resources) >= 4096 || g.allocated+int(w*h*4) > gpuMaxBytes {
			return gpuNoMemory
		}
		pixels := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
		g.resources[id] = &gpuResource{RGBA: pixels, format: format}
		g.allocated += len(pixels.Pix)
		return gpuOK
	case 0x102, 0x106, 0x107: // UNREF、ATTACH_BACKING、DETACH_BACKING
		r := g.resources[id]
		if r == nil {
			return gpuBadResource
		}
		if op == 0x106 {
			return g.attach(ram, r, le.Uint32(data[4:]), data[8:])
		}
		g.allocated -= 16 * len(r.backing)
		r.backing = nil
		if op == 0x102 {
			if g.scanout == r {
				g.scanout, g.dirty = nil, true
			}
			if g.cursor == r {
				g.cursor, g.dirty = nil, true
			}
			g.allocated -= len(r.Pix)
			delete(g.resources, id)
		}
		return gpuOK
	case 0x103, 0x104, 0x105: // SET_SCANOUT、RESOURCE_FLUSH、TRANSFER_TO_HOST_2D
		if len(data) < 24 {
			return gpuBadParam
		}
		switch op {
		case 0x103:
			if le.Uint32(data[16:]) != 0 {
				return gpuBadScanout
			}
			id = le.Uint32(data[20:])
			if id == 0 {
				g.scanout, g.dirty = nil, true
				return gpuOK
			}
		case 0x104:
			id = le.Uint32(data[16:])
		case 0x105:
			if len(data) < 32 {
				return gpuBadParam
			}
			id = le.Uint32(data[24:])
		}
		r := g.resources[id]
		if r == nil {
			return gpuBadResource
		}
		x, y := le.Uint32(data), le.Uint32(data[4:])
		w, h := le.Uint32(data[8:]), le.Uint32(data[12:])
		if w == 0 || h == 0 || uint64(x)+uint64(w) > uint64(r.Rect.Dx()) || uint64(y)+uint64(h) > uint64(r.Rect.Dy()) {
			return gpuBadParam
		}
		area := image.Rect(int(x), int(y), int(x+w), int(y+h))
		switch op {
		case 0x103:
			g.scanout, g.view, g.dirty = r, area, true
		case 0x104:
			if g.scanout == r && area.Overlaps(g.view) {
				g.dirty = true
			}
		case 0x105:
			if !r.upload(ram, area, le.Uint64(data[16:])) {
				return gpuBadParam
			}
		}
		return gpuOK
	}
	return gpuError
}

func (g *GPU) attach(ram *memory.RAM, r *gpuResource, count uint32, entries []byte) uint32 {
	if r.backing != nil || count == 0 || count > gpuMaxPages || int(count)*16 != len(entries) {
		return gpuBadParam
	}
	if g.allocated+len(entries) > gpuMaxBytes {
		return gpuNoMemory
	}
	pages := make([]gpuPage, count)
	var end uint64
	for i := range pages {
		addr, length := le.Uint64(entries), uint64(le.Uint32(entries[8:]))
		if _, err := ram.Range(addr, length); length == 0 || err != nil {
			return gpuBadParam
		}
		end += length
		pages[i] = gpuPage{addr, end}
		entries = entries[16:]
	}
	g.allocated += len(pages) * 16
	r.backing = pages
	return gpuOK
}

// offset 已指向矩形左上角。只拷贝更新区域，各行间距仍为完整资源的宽度。
func (r *gpuResource) upload(ram *memory.RAM, area image.Rectangle, offset uint64) bool {
	span := uint64((area.Dy()-1)*r.Stride + area.Dx()*4)
	pages := r.backing
	if len(pages) == 0 || span > pages[len(pages)-1].end || offset > pages[len(pages)-1].end-span {
		return false
	}
	var base uint64
	for y := area.Min.Y; y < area.Max.Y; y++ {
		start := r.PixOffset(area.Min.X, y)
		line := r.Pix[start : start+area.Dx()*4]
		for dst, pos := line, offset; len(dst) != 0; {
			for pos >= pages[0].end {
				base, pages = pages[0].end, pages[1:]
			}
			n := min(uint64(len(dst)), pages[0].end-pos)
			var dma memory.DMA
			src, err := ram.MapDMA(&dma, pages[0].addr+(pos-base), n)
			if err != nil {
				return false
			}
			dma.Lock(ram)
			copy(dst, src)
			dma.Unlock(ram)
			dst, pos = dst[n:], pos+n
		}
		r.convert(line)
		offset += uint64(r.Stride)
	}
	return true
}

// Linux 的 DRM dumb buffer 一律声明为 XRGB8888，64×64 光标却会在 X 字节里写透明度。
// 先保留这部分信息，到合成主画面时再将显示平面设为不透明。
func (r *gpuResource) convert(line []byte) {
	switch r.format {
	case 67, 134: // RGBA、RGBX
		return
	case 1, 2: // BGRA、BGRX
		for ; len(line) >= 4; line = line[4:] {
			line[0], line[2] = line[2], line[0]
		}
	case 3, 4: // ARGB、XRGB
		for ; len(line) >= 4; line = line[4:] {
			line[0], line[1], line[2], line[3] = line[1], line[2], line[3], line[0]
		}
	case 68, 121: // XBGR、ABGR
		for ; len(line) >= 4; line = line[4:] {
			line[0], line[1], line[2], line[3] = line[3], line[2], line[1], line[0]
		}
	}
}

// 光标队列只归还描述符，无控制响应。Windows 和 Linux 宿主都使用相同的合成路径。
func (g *GPU) moveCursor(_ *memory.RAM, cmd []byte) ([]byte, error) {
	if len(cmd) < 40 || le.Uint32(cmd[24:]) != 0 {
		return nil, nil
	}
	switch le.Uint32(cmd) {
	case 0x300: // UPDATE_CURSOR
		if len(cmd) < 56 {
			return nil, nil
		}
		id := le.Uint32(cmd[40:])
		r := g.resources[id]
		x, y := le.Uint32(cmd[44:]), le.Uint32(cmd[48:])
		if id != 0 && (r == nil || r.Rect.Dx() != 64 || r.Rect.Dy() != 64 || x >= 64 || y >= 64) {
			return nil, nil
		}
		g.cursor = r
		g.hot = image.Pt(int(x), int(y))
	case 0x301: // MOVE_CURSOR
	default:
		return nil, nil
	}
	g.pos = image.Pt(int(int32(le.Uint32(cmd[28:]))), int(int32(le.Uint32(cmd[32:]))))
	g.dirty = true
	return nil, nil
}

// Frame 在两轮执行之间取出快照。只复用发送端已归还的缓冲，新连接要重绘首帧。
func (g *GPU) Frame(frame *image.RGBA, force bool) *image.RGBA {
	if !g.dirty && !force {
		return nil
	}
	g.dirty = false
	size := g.mode
	if g.scanout != nil {
		size = g.view.Size()
	}
	if frame == nil || frame.Rect.Size() != size {
		frame = image.NewRGBA(image.Rectangle{Max: size})
	}
	if g.scanout == nil {
		draw.Draw(frame, frame.Rect, image.Black, image.Point{}, draw.Src)
		return frame
	}
	draw.Draw(frame, frame.Rect, g.scanout.RGBA, g.view.Min, draw.Src)
	for i := 3; i < len(frame.Pix); i += 4 {
		frame.Pix[i] = 255
	}
	if g.cursor != nil {
		dest := g.cursor.Rect.Add(g.pos.Sub(g.hot))
		draw.Draw(frame, dest, g.cursor.RGBA, image.Point{}, draw.Over)
	}
	return frame
}
