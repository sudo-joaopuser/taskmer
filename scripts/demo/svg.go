package main

import (
	"fmt"
	"html"
	"image/color"
	"os"
	"strconv"
	"strings"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Sizes of the picture, in pixels.
const (
	cellW, cellH = 8.4, 18.5
	pad          = 16
	titleH       = 36
	footH        = 50
	background   = "#15161a"
	foreground   = "#c8c8c8"
)

var basic = [16]string{
	"#15161a", "#ff6b6b", "#87d787", "#ffd75f", "#6ca8f0", "#c792ea", "#6fd3d3", "#d0d0d0",
	"#767676", "#ff8585", "#a5e6a5", "#ffe48a", "#8dbdf5", "#d9b0f2", "#93e3e3", "#ffffff",
}

func hex(c color.Color, fallback string) string {
	switch c := c.(type) {
	case nil:
		return fallback
	case ansi.BasicColor:
		return basic[int(c)&15]
	case ansi.IndexedColor:
		if c < 16 {
			return basic[c]
		}
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

func num(f float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(f, 'f', 2, 64), "0"), ".")
}

func rect(x, y, w, h float64, fill string) string {
	return fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s" fill="%s"/>`, num(x), num(y), num(w), num(h), fill)
}

// corners says which sides of the cell each line reaches: up, right, down, left.
var corners = map[string][4]bool{
	"│": {true, false, true, false}, "┌": {false, true, true, false}, "┐": {false, false, true, true},
	"└": {true, true, false, false}, "┘": {true, false, false, true},
}

// drawShape draws lines and blocks, so that they join whatever the font is.
func drawShape(s string, x, w float64, fill string) (string, bool) {
	const mid = cellH / 2
	switch {
	case s == "━":
		return rect(x, mid-1.25, w, 2.5, fill), true
	case s == "─":
		return rect(x, mid-0.5, w, 1, fill), true
	case s == "▌":
		return rect(x, 0, cellW/2, cellH, fill), true
	case s >= "▁" && s <= "█":
		h := cellH * 0.8 * float64([]rune(s)[0]-0x2580) / 8
		return rect(x, cellH*0.85-h, w-1, h, fill), true
	}
	c, ok := corners[s]
	if !ok {
		return "", false
	}
	out, cx := "", x+cellW/2
	if c[0] || c[2] {
		y, h := 0.0, cellH
		if !c[0] {
			y, h = mid, mid
		} else if !c[2] {
			h = mid
		}
		out += rect(cx-0.5, y, 1, h, fill)
	}
	if c[1] {
		out += rect(cx, mid-0.5, cellW/2, 1, fill)
	}
	if c[3] {
		out += rect(x, mid-0.5, cellW/2, 1, fill)
	}
	return out, true
}

// drawLine draws a line of the screen.
func drawLine(emu *cvt.SafeEmulator, y int) string {
	type look struct {
		fg, bg       string
		bold, strike bool
	}
	var out strings.Builder
	var word strings.Builder
	var now look
	start, width := 0, 0
	flush := func() {
		text := strings.TrimRight(word.String(), " ")
		if text != "" {
			n := width - (word.Len() - len(text))
			x := float64(start) * cellW
			attrs := ""
			if now.fg != foreground {
				attrs += ` fill="` + now.fg + `"`
			}
			if now.bold {
				attrs += ` class="b"`
			}
			if n > 1 {
				attrs += fmt.Sprintf(` textLength="%s"`, num(float64(n)*cellW))
			}
			fmt.Fprintf(&out, `<text x="%s" y="%s"%s>%s</text>`, num(x), num(cellH*0.73), attrs, html.EscapeString(text))
			if now.strike {
				out.WriteString(rect(x, cellH/2, float64(n)*cellW, 1, now.fg))
			}
		}
		word.Reset()
		width = 0
	}
	blank := 0
	for x := 0; x < cols; x++ {
		c := emu.CellAt(x, y)
		if c == nil || c.Width == 0 {
			continue
		}
		l := look{fg: hex(c.Style.Fg, foreground), bg: hex(c.Style.Bg, ""), bold: c.Style.Attrs&uv.AttrBold != 0, strike: c.Style.Attrs&uv.AttrStrikethrough != 0}
		if c.Style.Attrs&uv.AttrReverse != 0 {
			l.fg, l.bg = hex(c.Style.Bg, background), hex(c.Style.Fg, foreground)
		}
		s, px := c.Content, float64(x)*cellW
		if l.bg != "" && l.bg != background {
			out.WriteString(rect(px, 0, float64(c.Width)*cellW+0.3, cellH, l.bg))
		}
		if s == "" || s == " " {
			if blank++; blank > 1 { // a wide gap ends the word, to keep columns in place
				flush()
			} else if width > 0 {
				word.WriteByte(' ')
				width++
			}
			continue
		}
		blank = 0
		if s == "━" || s == "─" { // one long line instead of many pieces
			n := 1
			for x+n < cols {
				next := emu.CellAt(x+n, y)
				if next == nil || next.Content != s || hex(next.Style.Fg, foreground) != l.fg {
					break
				}
				n++
			}
			flush()
			shape, _ := drawShape(s, px, float64(n)*cellW, l.fg)
			out.WriteString(shape)
			x += n - 1
			continue
		}
		if shape, ok := drawShape(s, px, cellW, l.fg); ok {
			flush()
			out.WriteString(shape)
			continue
		}
		if width == 0 || l != now {
			flush()
			now, start = l, x
		}
		word.WriteString(s)
		width += c.Width
	}
	flush()
	return out.String()
}

var keyNames = map[string]string{
	"enter": "Enter", "esc": "Esc", "up": "↑", "down": "↓", "end": "End", "space": "Space", "ctrl+t": "Ctrl+T", "f3": "F3", "f5": "F5",
}

// save writes the recording as an animated SVG. Each line of the screen is a
// strip with everything it showed, that moves to the right place at the right
// time: lines that do not change cost nothing.
func (r *recorder) save(path, title string, rest time.Duration) error {
	total := r.now + rest
	pct := func(t time.Duration) string {
		return strconv.FormatFloat(100*float64(t)/float64(total), 'f', 3, 64) + "%"
	}
	width, height := float64(cols*cellW+2*pad), float64(titleH+rows*cellH+footH)
	defs, ids := strings.Builder{}, map[string]string{}
	use := func(s string) string {
		id, ok := ids[s]
		if !ok {
			id = "l" + strconv.FormatInt(int64(len(ids)), 36)
			ids[s] = id
			fmt.Fprintf(&defs, `<g id="%s">%s</g>`, id, s)
		}
		return id
	}

	var css, body strings.Builder
	film := func(name string, n int, at func(int) time.Duration, move func(int) string) {
		fmt.Fprintf(&css, "#%s{animation-name:%s}@keyframes %s{", name, name, name)
		for i := range n {
			p := pct(at(i))
			if i == 0 {
				p = "0%"
			}
			fmt.Fprintf(&css, "%s{transform:translate(%s)}", p, move(i))
		}
		fmt.Fprintf(&css, "to{transform:translate(%s)}}\n", move(n-1))
	}
	const step = cols*cellW + 40
	for y, list := range r.lines {
		top := num(float64(y) * cellH)
		if len(list) == 1 {
			if list[0].what != "" {
				fmt.Fprintf(&body, `<use href="#%s" y="%s"/>`, use(list[0].what), top)
			}
			continue
		}
		name := fmt.Sprintf("s%d", y)
		fmt.Fprintf(&body, `<g transform="translate(0 %s)"><g id="%s" class="f">`, top, name)
		for i, c := range list {
			if c.what != "" {
				fmt.Fprintf(&body, `<use href="#%s" x="%s"/>`, use(c.what), num(float64(i)*step))
			}
		}
		body.WriteString("</g></g>")
		film(name, len(list), func(i int) time.Duration { return list[i].at }, func(i int) string { return num(-float64(i)*step) + "px" })
	}
	fmt.Fprintf(&body, `<rect id="cur" class="f" width="%s" height="%s" y="1" fill="#fff" opacity=".6"/>`, num(cellW), num(cellH-2))
	film("cur", len(r.cursor), func(i int) time.Duration { return r.cursor[i].at }, func(i int) string {
		x, y := -99.0, 0.0
		if r.cursor[i].what != "" {
			_, _ = fmt.Sscan(r.cursor[i].what, &x, &y)
		}
		return num(x*cellW) + "px," + num(y*cellH) + "px"
	})

	// What is shown for a while: captions, and the keys.
	var foot strings.Builder
	show := func(name, what string, from, to time.Duration) {
		const fade = 160 * time.Millisecond
		fmt.Fprintf(&foot, `<g id="%s" class="o">%s</g>`, name, what)
		fmt.Fprintf(&css, "#%s{animation-name:%s}@keyframes %s{0%%,%s{opacity:0}%s,%s{opacity:1}%s,to{opacity:0}}\n",
			name, name, name, pct(from), pct(from+fade), pct(max(to-fade, from+fade)), pct(to))
	}
	base := titleH + rows*cellH + 31
	for i, c := range r.captions {
		to := total
		if i+1 < len(r.captions) {
			to = r.captions[i+1].at
		}
		show(fmt.Sprintf("c%d", i), fmt.Sprintf(`<text class="c" x="%d" y="%s">%s</text>`, pad, num(base), html.EscapeString(c.what)), c.at, to)
	}
	for i, k := range r.keys {
		to := k.at + 1100*time.Millisecond
		if i+1 < len(r.keys) {
			to = min(to, r.keys[i+1].at)
		}
		name, ok := keyNames[k.what]
		if !ok {
			name = strings.ToUpper(k.what)
		}
		w := float64(len([]rune(name)))*8.6 + 20
		show(fmt.Sprintf("k%d", i), fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="26" rx="6" fill="#2a2c34" stroke="#4a4d59"/><text class="k" x="%s" y="%s">%s</text>`,
			num(width-pad-w), num(base-19), num(w), num(width-pad-w/2), num(base-1), html.EscapeString(name)), k.at, to)
	}

	seconds := num(total.Seconds())
	out := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %[1]s %[2]s" width="%[1]s" height="%[2]s" role="img" aria-label="%[3]s">
<title>%[3]s</title>
<style>
svg{fill:%[4]s}text{font:14px ui-monospace,"Cascadia Mono","SF Mono",Menlo,Consolas,"DejaVu Sans Mono",monospace;white-space:pre}.b{font-weight:700}
.c,.k,.t{font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}.c{font-size:17px;font-weight:600;fill:#fff}.k{font-size:14px;font-weight:600;fill:#fff;text-anchor:middle}.t{font-size:13px;fill:#7d7f8a;text-anchor:middle}
.f,.o,#bar{animation-duration:%[5]ss;animation-iteration-count:infinite}.f{animation-timing-function:step-end}.o{opacity:0;animation-timing-function:linear}
#bar{animation-name:bar;animation-timing-function:linear;transform:scaleX(0)}@keyframes bar{from{transform:scaleX(0)}to{transform:scaleX(1)}}
%[6]s</style>
<defs>%[7]s<clipPath id="screen"><rect width="%[8]s" height="%[9]s"/></clipPath><clipPath id="win"><rect width="%[1]s" height="%[2]s" rx="12"/></clipPath></defs>
<g clip-path="url(#win)"><rect width="%[1]s" height="%[2]s" fill="%[10]s"/><rect width="%[1]s" height="%[11]d" fill="#1e1f25"/><rect y="%[12]s" width="%[1]s" height="%[13]d" fill="#1e1f25"/>
<circle cx="21" cy="18" r="6" fill="#ff5f57"/><circle cx="41" cy="18" r="6" fill="#febc2e"/><circle cx="61" cy="18" r="6" fill="#28c840"/><text class="t" x="%[14]s" y="23">taskmer</text>
<g transform="translate(%[15]d %[16]d)"><g clip-path="url(#screen)">%[17]s</g></g>
%[18]s<rect id="bar" y="%[19]s" width="%[1]s" height="2" fill="#87d787"/></g>
<rect x=".5" y=".5" width="%[20]s" height="%[21]s" rx="11.5" fill="none" stroke="#33353f"/>
</svg>
`, num(width), num(height), html.EscapeString(title), foreground, seconds, css.String(), defs.String(), num(cols*cellW), num(rows*cellH), background,
		titleH, num(height-footH+8), footH-8, num(width/2), pad, titleH+6, body.String(), foot.String(), num(height-2), num(width-1), num(height-1))
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		return err
	}
	changes := 0
	for _, l := range r.lines {
		changes += len(l)
	}
	fmt.Printf("%s: %ss, %d line changes, %d KB\n", path, seconds, changes, len(out)/1024)
	return nil
}
