package main

import (
	"math"
	"time"
	"unsafe"
)

var (
	paper    = rgb(245, 237, 221)
	ink      = rgb(38, 37, 31)
	muted    = rgb(87, 81, 66)
	rule     = rgb(185, 173, 149)
	track    = rgb(222, 210, 186)
	over     = rgb(139, 56, 30)
	under    = rgb(39, 101, 59)
	dark     = rgb(15, 17, 16)
	darkRule = rgb(54, 59, 56)
	soft     = rgb(186, 194, 188)
)

type painter uintptr

// Solid brushes are cached per color for the process lifetime: a single
// dashboard paint issues hundreds of fills, each of which used to
// CreateSolidBrush+DeleteObject around the FillRect.
var brushes = map[color]uintptr{}

func (d painter) fill(x, y, ww, hh int, c color) {
	if ww <= 0 || hh <= 0 {
		return
	}
	r := rect{int32(x), int32(y), int32(x + ww), int32(y + hh)}
	b := brushes[c]
	if b == 0 {
		b = g("CreateSolidBrush", uintptr(c))
		if b == 0 {
			return
		}
		brushes[c] = b
	}
	u("FillRect", uintptr(d), uintptr(unsafe.Pointer(&r)), b)
}

type fontKey struct {
	face   string
	size   int
	weight int
}

func font(face string, size, weight int) uintptr {
	id := fontKey{face, size, weight}
	if f := fonts[id]; f != 0 {
		return f
	}
	f := g("CreateFontW", uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide(face))))
	fonts[id] = f
	return f
}
func (d painter) text(s string, x, y, ww, hh, size, weight int, face string, c color, align uintptr) {
	if s == "" {
		return
	}
	old := g("SelectObject", uintptr(d), font(face, size, weight))
	g("SetBkMode", uintptr(d), 1)
	g("SetTextColor", uintptr(d), uintptr(c))
	r := rect{int32(x), int32(y), int32(x + ww), int32(y + hh)}
	u("DrawTextW", uintptr(d), uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x8000|0x800|0x20|0x4|align)
	g("SelectObject", uintptr(d), old)
}
func (d painter) percentSign(number string, x, y int, c color) {
	var extent point
	dc := uintptr(d)
	prev := g("SelectObject", dc, font("Cambria", 30, 400))
	g("GetTextExtentPoint32W", dc, uintptr(unsafe.Pointer(wide(number))), uintptr(len(number)), uintptr(unsafe.Pointer(&extent)))
	g("SelectObject", dc, prev)
	d.text("%", x+int(extent.X)+1, y+14, 20, 18, 13, 400, "Cambria", c, 0)
}

func iconRadius() float64  { return float64(iconSize)/2 - 4 }
func badgeRadius() float64 { return float64(iconSize) * 4 / 30 }
func badgeCenter() (float64, float64) {
	o := iconRadius() * 0.864
	half := float64(iconSize) / 2
	return half + o, half - o
}
func sweep(dx, dy, left float64) bool {
	if left <= 0 {
		return false
	}
	angle := math.Atan2(dx, -dy)
	if angle < 0 {
		angle += 2 * math.Pi
	}
	return angle <= left/100*2*math.Pi
}

type iconCacheKey struct {
	leftBits uint64
	ok       bool
	deep     color
	alert    string
}

var (
	iconCacheValid bool
	iconCacheKeyV  iconCacheKey
	iconCachePx    [iconSize * iconSize]uint32
)

func paintIcon(d painter) {
	q, ok := data["Codex/Weekly"]
	deep := deepSeekAccent()
	key := iconCacheKey{math.Float64bits(q.Left), ok, deep, alertPeriod}
	if iconCacheValid && iconCacheKeyV == key {
		header := struct {
			Size                   uint32
			Width, Height          int32
			Planes, Bits           uint16
			Compression, ImageSize uint32
			XPels, YPels           int32
			Used, Important        uint32
		}{Size: 40, Width: iconSize, Height: -iconSize, Planes: 1, Bits: 32}
		g("SetDIBitsToDevice", uintptr(d), 0, 0, iconSize, iconSize, 0, 0, 0, iconSize,
			uintptr(unsafe.Pointer(&iconCachePx[0])), uintptr(unsafe.Pointer(&header)), 0)
		return
	}
	R := iconRadius()
	half := float64(iconSize) / 2
	edge := R * R
	rim := (R - 1.5) * (R - 1.5)
	bcx, bcy := badgeCenter()
	br := badgeRadius()
	halo := (br + 1) * (br + 1)
	br2 := br * br

	// Sample the rings at subpixel positions, then draw at native size.
	const samples = 8
	var pixels [iconSize * iconSize]uint32
	for y := 0; y < iconSize; y++ {
		for x := 0; x < iconSize; x++ {
			var red, green, blue uint32
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/samples - half
					dy := float64(y) + (float64(sy)+0.5)/samples - half
					c := deep
					radiusSquared := dx*dx + dy*dy
					if radiusSquared <= edge {
						c = darkRule
						if radiusSquared >= rim {
							c = deep
						} else if ok && sweep(dx, dy, q.Left) {
							c = deep
						}
					}
					if alertPeriod != "" {
						bx, by := float64(x)+(float64(sx)+0.5)/samples-bcx, float64(y)+(float64(sy)+0.5)/samples-bcy
						badge := bx*bx + by*by
						if badge <= halo {
							c = dark
							if badge <= br2 {
								c = rgb(212, 217, 214)
								if alertPeriod == "Peak" {
									c = rgb(243, 121, 121)
								}
							}
						}
					}
					red += uint32(c & 255)
					green += uint32(c >> 8 & 255)
					blue += uint32(c >> 16 & 255)
				}
			}
			const count = samples * samples
			pixels[y*iconSize+x] = red/count<<16 | green/count<<8 | blue/count
		}
	}
	iconCachePx = pixels
	iconCacheKeyV = key
	iconCacheValid = true
	header := struct {
		Size                   uint32
		Width, Height          int32
		Planes, Bits           uint16
		Compression, ImageSize uint32
		XPels, YPels           int32
		Used, Important        uint32
	}{Size: 40, Width: iconSize, Height: -iconSize, Planes: 1, Bits: 32}
	g("SetDIBitsToDevice", uintptr(d), 0, 0, iconSize, iconSize, 0, 0, 0, iconSize,
		uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&header)), 0)
}

// Per-window double buffers are kept for reuse: creating a compatible DC
// and bitmap on every paint (the pill animates at 60fps) was pure churn.
type paintBuffer struct {
	dc       uintptr
	bitmap   uintptr
	previous uintptr
	ww, hh   uintptr
}

var paintBuffers = map[uintptr]*paintBuffer{}

func paintBufferFor(hwnd, dc, ww, hh uintptr) *paintBuffer {
	buf := paintBuffers[hwnd]
	if buf != nil && buf.ww == ww && buf.hh == hh {
		return buf
	}
	if buf != nil {
		g("SelectObject", buf.dc, buf.previous)
		g("DeleteObject", buf.bitmap)
		g("DeleteDC", buf.dc)
		delete(paintBuffers, hwnd)
	}
	mem := g("CreateCompatibleDC", dc)
	if mem == 0 {
		return nil
	}
	bitmap := g("CreateCompatibleBitmap", dc, ww, hh)
	if bitmap == 0 {
		g("DeleteDC", mem)
		return nil
	}
	previous := g("SelectObject", mem, bitmap)
	buf = &paintBuffer{dc: mem, bitmap: bitmap, previous: previous, ww: ww, hh: hh}
	paintBuffers[hwnd] = buf
	return buf
}

func releasePaintResources() {
	for id, f := range fonts {
		if f != 0 {
			g("DeleteObject", f)
		}
		delete(fonts, id)
	}
	for c, b := range brushes {
		if b != 0 {
			g("DeleteObject", b)
		}
		delete(brushes, c)
	}
	for hwnd, buf := range paintBuffers {
		if buf != nil {
			g("SelectObject", buf.dc, buf.previous)
			g("DeleteObject", buf.bitmap)
			g("DeleteDC", buf.dc)
		}
		delete(paintBuffers, hwnd)
	}
}

func paintWindow(hwnd uintptr) {
	paintStart := time.Now()
	var ps paint
	dc := u("BeginPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	defer u("EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	var area rect
	u("GetClientRect", hwnd, uintptr(unsafe.Pointer(&area)))
	ww, hh := uintptr(area.R), uintptr(area.B)
	if ww == 0 || hh == 0 {
		return
	}
	buf := paintBufferFor(hwnd, dc, ww, hh)
	if buf == nil {
		return
	}
	mem := buf.dc
	d := painter(mem)
	now := time.Now()
	switch hwnd {
	case launch:
		paintIcon(d)
	case dashboard:
		paintDashboard(d, now, true)
	case preview:
		paintHover(d, now)
	case pill:
		paintPill(d, now)
	default:
		d.fill(0, 0, int(ww), int(hh), dark)
	}
	g("BitBlt", dc, 0, 0, ww, hh, mem, 0, 0, 0x00cc0020)
	if perfLogPath != "" {
		if dur := time.Since(paintStart); dur > 4*time.Millisecond {
			perfLog("slow paint hwnd=%d %s", hwnd, dur.Round(100*time.Microsecond))
		}
	}
}
