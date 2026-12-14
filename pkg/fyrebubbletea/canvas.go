package fyrebubbletea

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// Braille dot bitmasks for a 2x4 sub-pixel cell (Unicode U+2800..U+28FF).
var brailleBit = [4][2]uint8{
	{0x01, 0x08}, // row 0: dots 1, 4
	{0x02, 0x10}, // row 1: dots 2, 5
	{0x04, 0x20}, // row 2: dots 3, 6
	{0x40, 0x80}, // row 3: dots 7, 8
}

type canvasBuffer struct {
	cols, rows int
	pxW, pxH   int
	mode       string // "braille", "halfblock", "ascii"
	xMin, xMax float64
	yMin, yMax float64
	pixels     []bool
	colors     []color.Color
}

const (
	maxCanvasCols = 256
	maxCanvasRows = 128
)

func newCanvasBuffer(cols, rows int, mode string, xMin, xMax, yMin, yMax float64) *canvasBuffer {
	if cols < 4 {
		cols = 4
	}
	if cols > maxCanvasCols {
		cols = maxCanvasCols
	}
	if rows < 2 {
		rows = 2
	}
	if rows > maxCanvasRows {
		rows = maxCanvasRows
	}
	subX, subY := 1, 1
	switch mode {
	case "braille":
		subX, subY = 2, 4
	case "halfblock":
		subX, subY = 1, 2
	default:
		mode = "ascii"
	}
	pxW := cols * subX
	pxH := rows * subY
	if xMax <= xMin {
		xMax = xMin + 100
	}
	if yMax <= yMin {
		yMax = yMin + 100
	}
	return &canvasBuffer{
		cols:   cols,
		rows:   rows,
		pxW:    pxW,
		pxH:    pxH,
		mode:   mode,
		xMin:   xMin,
		xMax:   xMax,
		yMin:   yMin,
		yMax:   yMax,
		pixels: make([]bool, pxW*pxH),
		colors: make([]color.Color, pxW*pxH),
	}
}

func (cb *canvasBuffer) mapX(x float64) int {
	t := (x - cb.xMin) / (cb.xMax - cb.xMin)
	return int(math.Round(t * float64(cb.pxW-1)))
}

func (cb *canvasBuffer) mapY(y float64) int {
	// Cartesian y-up: yMax maps to top (0), yMin maps to bottom (pxH-1).
	t := (cb.yMax - y) / (cb.yMax - cb.yMin)
	return int(math.Round(t * float64(cb.pxH-1)))
}

func (cb *canvasBuffer) setPixel(px, py int, c color.Color) {
	if px < 0 || px >= cb.pxW || py < 0 || py >= cb.pxH {
		return
	}
	idx := py*cb.pxW + px
	cb.pixels[idx] = true
	if c != nil {
		cb.colors[idx] = c
	}
}

func (cb *canvasBuffer) drawLinePx(x0, y0, x1, y1 int, c color.Color) {
	// Clip segment to canvas bounds [0, pxW-1] x [0, pxH-1] via Liang-Barsky so
	// extreme coordinates like x=1e9 never burn CPU in an unbounded Bresenham loop.
	cx0, cy0, cx1, cy1, visible := clipLineToBounds(
		float64(x0), float64(y0), float64(x1), float64(y1),
		0, 0, float64(cb.pxW-1), float64(cb.pxH-1),
	)
	if !visible {
		return
	}
	x0, y0 = int(math.Round(cx0)), int(math.Round(cy0))
	x1, y1 = int(math.Round(cx1)), int(math.Round(cy1))

	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	dy := y1 - y0
	if dy > 0 {
		dy = -dy
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx + dy
	maxSteps := (cb.pxW + cb.pxH) * 4 + 16
	for steps := 0; steps < maxSteps; steps++ {
		cb.setPixel(x0, y0, c)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 >= dy {
			if x0 == x1 {
				break
			}
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			if y0 == y1 {
				break
			}
			err += dx
			y0 += sy
		}
	}
}

func clipLineToBounds(x0, y0, x1, y1, minX, minY, maxX, maxY float64) (float64, float64, float64, float64, bool) {
	dx := x1 - x0
	dy := y1 - y0
	t0, t1 := 0.0, 1.0
	p := [4]float64{-dx, dx, -dy, dy}
	q := [4]float64{x0 - minX, maxX - x0, y0 - minY, maxY - y0}
	for i := 0; i < 4; i++ {
		if p[i] == 0 {
			if q[i] < 0 {
				return 0, 0, 0, 0, false
			}
		} else {
			r := q[i] / p[i]
			if p[i] < 0 {
				if r > t1 {
					return 0, 0, 0, 0, false
				}
				if r > t0 {
					t0 = r
				}
			} else {
				if r < t0 {
					return 0, 0, 0, 0, false
				}
				if r < t1 {
					t1 = r
				}
			}
		}
	}
	return x0 + t0*dx, y0 + t0*dy, x0 + t1*dx, y0 + t1*dy, true
}

func (cb *canvasBuffer) drawRect(x, y, w, h float64, fill bool, c color.Color) {
	px0, py0 := cb.mapX(x), cb.mapY(y+h)
	px1, py1 := cb.mapX(x+w), cb.mapY(y)
	if px0 > px1 {
		px0, px1 = px1, px0
	}
	if py0 > py1 {
		py0, py1 = py1, py0
	}
	if px1 < 0 || px0 >= cb.pxW || py1 < 0 || py0 >= cb.pxH {
		return
	}
	if fill {
		if px0 < 0 {
			px0 = 0
		}
		if px1 >= cb.pxW {
			px1 = cb.pxW - 1
		}
		if py0 < 0 {
			py0 = 0
		}
		if py1 >= cb.pxH {
			py1 = cb.pxH - 1
		}
		for py := py0; py <= py1; py++ {
			for px := px0; px <= px1; px++ {
				cb.setPixel(px, py, c)
			}
		}
		return
	}
	cb.drawLinePx(px0, py0, px1, py0, c)
	cb.drawLinePx(px1, py0, px1, py1, c)
	cb.drawLinePx(px1, py1, px0, py1, c)
	cb.drawLinePx(px0, py1, px0, py0, c)
}

func (cb *canvasBuffer) drawCircle(cx, cy, r float64, fill bool, c color.Color) {
	if r <= 0 {
		cb.setPixel(cb.mapX(cx), cb.mapY(cy), c)
		return
	}
	steps := 36
	if r > 9 {
		if r*4 > 360 {
			steps = 360
		} else {
			steps = int(r * 4)
		}
	}
	if fill {
		pxMin := cb.mapX(cx - r)
		pxMax := cb.mapX(cx + r)
		pyMin := cb.mapY(cy + r)
		pyMax := cb.mapY(cy - r)
		if pxMin > pxMax {
			pxMin, pxMax = pxMax, pxMin
		}
		if pyMin > pyMax {
			pyMin, pyMax = pyMax, pyMin
		}
		if pxMax < 0 || pxMin >= cb.pxW || pyMax < 0 || pyMin >= cb.pxH {
			return
		}
		if pxMin < 0 {
			pxMin = 0
		}
		if pxMax >= cb.pxW {
			pxMax = cb.pxW - 1
		}
		if pyMin < 0 {
			pyMin = 0
		}
		if pyMax >= cb.pxH {
			pyMax = cb.pxH - 1
		}
		for py := pyMin; py <= pyMax; py++ {
			wy := cb.yMax - (float64(py)/float64(maxInt(1, cb.pxH-1)))*(cb.yMax-cb.yMin)
			for px := pxMin; px <= pxMax; px++ {
				wx := cb.xMin + (float64(px)/float64(maxInt(1, cb.pxW-1)))*(cb.xMax-cb.xMin)
				dx := wx - cx
				dy := wy - cy
				if dx*dx+dy*dy <= r*r {
					cb.setPixel(px, py, c)
				}
			}
		}
		return
	}
	prevX, prevY := 0, 0
	for i := 0; i <= steps; i++ {
		ang := (2 * math.Pi * float64(i)) / float64(steps)
		px := cb.mapX(cx + r*math.Cos(ang))
		py := cb.mapY(cy + r*math.Sin(ang))
		if i > 0 {
			cb.drawLinePx(prevX, prevY, px, py, c)
		}
		prevX, prevY = px, py
	}
}

func (cb *canvasBuffer) drawWave(amp, freq, phase, offsetY float64, c color.Color) {
	prevX, prevY := 0, 0
	for px := 0; px < cb.pxW; px++ {
		t := float64(px) / float64(maxInt(1, cb.pxW-1))
		y := offsetY + amp*math.Sin(2*math.Pi*freq*t+phase)
		py := cb.mapY(y)
		if px > 0 {
			cb.drawLinePx(prevX, prevY, px, py, c)
		} else {
			cb.setPixel(px, py, c)
		}
		prevX, prevY = px, py
	}
}

func (cb *canvasBuffer) drawOrbit(cx, cy, rx, ry, angle float64, points int, ringColor, dotColor color.Color) {
	if points < 12 {
		points = 48
	}
	prevX, prevY := 0, 0
	for i := 0; i <= points; i++ {
		ang := (2 * math.Pi * float64(i)) / float64(points)
		px := cb.mapX(cx + rx*math.Cos(ang))
		py := cb.mapY(cy + ry*math.Sin(ang))
		if i > 0 {
			cb.drawLinePx(prevX, prevY, px, py, ringColor)
		}
		prevX, prevY = px, py
	}
	// Draw satellite marker as a small 3x3 cluster along the orbit.
	ox := cb.mapX(cx + rx*math.Cos(angle))
	oy := cb.mapY(cy + ry*math.Sin(angle))
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			cb.setPixel(ox+dx, oy+dy, dotColor)
		}
	}
}

func (cb *canvasBuffer) render(pal themePalette) string {
	lines := make([]string, cb.rows)
	switch cb.mode {
	case "braille":
		for row := 0; row < cb.rows; row++ {
			var sb strings.Builder
			for col := 0; col < cb.cols; col++ {
				var bits uint8
				var cellColor color.Color
				for sy := 0; sy < 4; sy++ {
					py := row*4 + sy
					for sx := 0; sx < 2; sx++ {
						px := col*2 + sx
						idx := py*cb.pxW + px
						if cb.pixels[idx] {
							bits |= brailleBit[sy][sx]
							if cb.colors[idx] != nil {
								cellColor = cb.colors[idx]
							}
						}
					}
				}
				r := rune(0x2800 + int(bits))
				if bits == 0 {
					sb.WriteRune('⠀')
				} else if !pal.mono && cellColor != nil {
					sb.WriteString(lipgloss.NewStyle().Foreground(cellColor).Render(string(r)))
				} else {
					sb.WriteRune(r)
				}
			}
			lines[row] = sb.String()
		}

	case "halfblock":
		for row := 0; row < cb.rows; row++ {
			var sb strings.Builder
			for col := 0; col < cb.cols; col++ {
				topIdx := (row*2)*cb.pxW + col
				botIdx := (row*2+1)*cb.pxW + col
				topOn := cb.pixels[topIdx]
				botOn := cb.pixels[botIdx]
				topCol := cb.colors[topIdx]
				botCol := cb.colors[botIdx]
				if topCol == nil {
					topCol = pal.accent
				}
				if botCol == nil {
					botCol = pal.accent
				}
				switch {
				case topOn && botOn:
					if pal.mono {
						sb.WriteRune('█')
					} else if topCol == botCol {
						sb.WriteString(lipgloss.NewStyle().Foreground(topCol).Render("█"))
					} else {
						sb.WriteString(lipgloss.NewStyle().Foreground(topCol).Background(botCol).Render("▀"))
					}
				case topOn:
					if pal.mono {
						sb.WriteRune('▀')
					} else {
						sb.WriteString(lipgloss.NewStyle().Foreground(topCol).Render("▀"))
					}
				case botOn:
					if pal.mono {
						sb.WriteRune('▄')
					} else {
						sb.WriteString(lipgloss.NewStyle().Foreground(botCol).Render("▄"))
					}
				default:
					sb.WriteByte(' ')
				}
			}
			lines[row] = sb.String()
		}

	default: // ascii
		for row := 0; row < cb.rows; row++ {
			var sb strings.Builder
			for col := 0; col < cb.cols; col++ {
				idx := row*cb.pxW + col
				if cb.pixels[idx] {
					if !pal.mono && cb.colors[idx] != nil {
						sb.WriteString(lipgloss.NewStyle().Foreground(cb.colors[idx]).Render("#"))
					} else {
						sb.WriteByte('#')
					}
				} else {
					sb.WriteByte(' ')
				}
			}
			lines[row] = sb.String()
		}
	}
	return strings.Join(lines, "\n")
}

func renderCanvasBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	sa := NewSafeAttributes(node, ctx)

	base := lipgloss.NewStyle()
	if b := strings.ToLower(attrOr(node, "border", "rounded")); b != "none" {
		if border, hasB, ok := resolveBorderKind(b, pal.unicode); ok && hasB {
			base = base.Border(border).Padding(0, 1)
			base = pal.applyBorderFg(base, pal.border)
		}
	}
	style, hints := resolveNodeStyle(node, base, ctx)
	frameW := style.GetHorizontalBorderSize() + style.GetHorizontalPadding() + style.GetHorizontalMargins()
	availW := maxInt(8, maxWidth-frameW)

	cols := sa.Int("width", minInt(availW, 44), 6, availW)
	rows := sa.Int("height", 8, 2, 40)
	if hints.Width > 0 && hints.Width-frameW >= 6 {
		cols = minInt(availW, hints.Width-frameW)
	}
	if hints.Height > 0 && hints.Height >= 2 {
		rows = minInt(40, hints.Height)
	}

	mode := strings.ToLower(attrOr(node, "marker", "braille"))
	if !pal.unicode {
		mode = "ascii"
	} else if mode != "braille" && mode != "halfblock" && mode != "ascii" {
		mode = "braille"
	}

	xMin := sa.Float("xMin", 0, -1e6, 1e6)
	xMax := sa.Float("xMax", 100, -1e6, 1e6)
	yMin := sa.Float("yMin", 0, -1e6, 1e6)
	yMax := sa.Float("yMax", 100, -1e6, 1e6)

	cb := newCanvasBuffer(cols, rows, mode, xMin, xMax, yMin, yMax)
	defaultColors := []color.Color{pal.info, pal.accent, pal.success, pal.warning, pal.danger}

	shapeIdx := 0
	for _, ch := range node.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement {
			continue
		}
		csa := NewSafeAttributes(ch, ctx)
		c := defaultColors[shapeIdx%len(defaultColors)]
		if cStr := attrOr(ch, "color", ""); cStr != "" {
			if parsed, ok := parseColorValue(cStr); ok {
				c = parsed
			}
		}
		shapeIdx++

		switch ch.Tag {
		case "CanvasLine":
			x1 := csa.Float("x1", xMin, -1e6, 1e6)
			y1 := csa.Float("y1", yMin, -1e6, 1e6)
			x2 := csa.Float("x2", xMax, -1e6, 1e6)
			y2 := csa.Float("y2", yMax, -1e6, 1e6)
			cb.drawLinePx(cb.mapX(x1), cb.mapY(y1), cb.mapX(x2), cb.mapY(y2), c)

		case "CanvasRect":
			x := csa.Float("x", xMin+10, -1e6, 1e6)
			y := csa.Float("y", yMin+10, -1e6, 1e6)
			w := csa.Float("width", (xMax-xMin)*0.3, 0, 1e6)
			h := csa.Float("height", (yMax-yMin)*0.3, 0, 1e6)
			fill := isTruthyExplicit(ch, "fill")
			cb.drawRect(x, y, w, h, fill, c)

		case "CanvasCircle":
			cx := csa.Float("cx", (xMin+xMax)/2, -1e6, 1e6)
			cy := csa.Float("cy", (yMin+yMax)/2, -1e6, 1e6)
			r := csa.Float("r", math.Min(xMax-xMin, yMax-yMin)*0.35, 0, 1e6)
			fill := isTruthyExplicit(ch, "fill")
			cb.drawCircle(cx, cy, r, fill, c)

		case "CanvasWave":
			amp := csa.Float("amplitude", (yMax-yMin)*0.35, 0, 1e6)
			freq := csa.Float("frequency", 2.0, 0.05, 50)
			phase := csa.Float("phase", 0, -1e4, 1e4)
			if !ctx.Profile.ReducedMotion {
				phase += float64(ctx.Tick) * 0.25
			}
			offsetY := csa.Float("offsetY", (yMin+yMax)/2, -1e6, 1e6)
			cb.drawWave(amp, freq, phase, offsetY, c)

		case "CanvasOrbit":
			cx := csa.Float("cx", (xMin+xMax)/2, -1e6, 1e6)
			cy := csa.Float("cy", (yMin+yMax)/2, -1e6, 1e6)
			rx := csa.Float("rx", (xMax-xMin)*0.35, 0, 1e6)
			ry := csa.Float("ry", (yMax-yMin)*0.35, 0, 1e6)
			speed := csa.Float("speed", 0.2, -20, 20)
			pts := csa.Int("points", 48, 12, 360)
			ang := 0.7
			if !ctx.Profile.ReducedMotion {
				ang += float64(ctx.Tick) * speed
			}
			cb.drawOrbit(cx, cy, rx, ry, ang, pts, c, pal.warning)
		}
	}

	rendered := cb.render(pal)
	var parts []renderedBlock
	if title := SanitizeTerminalText(attrOr(node, "title", ""), true); title != "" {
		titleStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
		parts = append(parts, renderedBlock{text: titleStyle.MaxWidth(cols).Render(title)})
	}
	parts = append(parts, renderedBlock{text: rendered})
	inner := joinVerticalBlocks(lipgloss.Left, 0, parts)

	if hasBoxVisuals(style, hints) {
		return wrapStyleBlock(style, inner)
	}
	return inner
}
