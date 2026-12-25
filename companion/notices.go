package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Game-style notices, drawn by ViceNet in the look of GTA VI's own (the game has no script natives for its
// help box or its phone feed, so ViceHook's overlay draws them):
//   - the help box, top left: "The next bus is estimated to arrive at 9:26 am." style;
//   - feed notifications with a round contact picture and an app badge: "Kenton / Bucked You $1,000".

type helpNote struct {
	text  string
	until time.Time
}

type feedNote struct {
	title, text string
	avatar      string // PNG path
	badge       string // PNG path
	until       time.Time
}

var (
	helpQ   []helpNote // shown one at a time
	helpCur *helpNote
	feedQ   []feedNote // up to three at once
)

// helpNotice: a notice (1.23: a card, never the hint box).
func helpNotice(text string) { notify(text) }

// helpNoticeOverlay: ViceNet's overlay copy of the help box, only when the game's can't be used (old VISE).
func helpNoticeOverlay(text string) {
	text = strings.TrimSpace(plainText(text))
	if text == "" {
		return
	}
	uiMu.Lock()
	if helpCur != nil && helpCur.text == text && time.Now().Before(helpCur.until) {
		uiMu.Unlock()
		return
	}
	for _, h := range helpQ {
		if h.text == text {
			uiMu.Unlock()
			return
		}
	}
	helpQ = append(helpQ, helpNote{text: text})
	if len(helpQ) > 4 {
		helpQ = helpQ[len(helpQ)-4:]
	}
	uiMu.Unlock()
	uiDirty()
}

// feedNotice (1.22): a card in the game's own HUD with the NPC's picture.
// (2.0.30) text messages alone keep the element they had before: the game's own help text ("Name: message"),
// else ViceNet's overlay card; every other notice uses the game UI cards.
func feedNotice(npc, title, text, app string) {
	// (2.0.77) one place for every notice: the game UI's cards when they can be shown (texts too, which used the
	// help box at the top left, a second place); otherwise the help box, otherwise ViceNet's own card
	if app == "sms" && !(gameConnected() && guiOK()) {
		t, b := uiText(title), uiText(text)
		if b == "" || !gameConnected() {
			return
		}
		if !nativeNotice(UICard, t, b, 6) {
			feedNoticeOverlay(npc, title, text, app)
		}
		return
	}
	if app == "sms" {
		// (2.2.6) every incoming text: GTA VI's own bottom-right phone pill (VISE 0.9.7+), with the sender's picture
		// and the SMS badge; vicenet_ui.luau falls back to the card on an older VISE
		gameUIx("sms", title, pillText(text), 6, nil, avatarFor(npc), nil, true) // (2.2.7) short: the phone has the rest
		return
	}
	gameUI(UICard, title, text, 6, nil, avatarFor(npc), nil)
}

// feedNoticeOverlay: the old overlay feed card (unused unless the game's UI can't be reached).
func feedNoticeOverlay(npc, title, text, app string) {
	title, text = plainText(title), plainText(text)
	av := avatarFor(npc)
	badge := ""
	switch app {
	case "buck":
		badge = uiImage("badge_buck.png", makeBuckBadge)
	case "sms":
		badge = uiImage("badge_sms.png", makeSMSBadge)
	}
	uiMu.Lock()
	feedQ = append(feedQ, feedNote{title: title, text: text, avatar: av, badge: badge, until: time.Now().Add(7 * time.Second)})
	if len(feedQ) > 3 {
		feedQ = feedQ[len(feedQ)-3:]
	}
	uiMu.Unlock()
	uiDirty()
}

// feedNoticeOverlayPic (1.23): the overlay feed card with any picture (an icon or a portrait).
func feedNoticeOverlayPic(title, text, pic string) {
	title, text = plainText(title), plainText(text)
	uiMu.Lock()
	feedQ = append(feedQ, feedNote{title: title, text: text, avatar: pic, until: time.Now().Add(7 * time.Second)})
	if len(feedQ) > 3 {
		feedQ = feedQ[len(feedQ)-3:]
	}
	uiMu.Unlock()
	uiDirty()
}

// uiIcon (1.23): ViceNet's notification icons, so a text, money, a place or a warning look different.
func uiIcon(name string) string {
	mk := map[string]func() image.Image{
		"sms": makeSMSBadge, "money": makeBuckBadge,
		"info":   func() image.Image { return makeIcon(color.NRGBA{0x3B, 0x82, 0xF6, 0xFF}, "i") },
		"pin":    func() image.Image { return makeIcon(color.NRGBA{0xE1, 0x1D, 0x74, 0xFF}, "pin") },
		"heart":  func() image.Image { return makeIcon(color.NRGBA{0xE5, 0x3E, 0x6B, 0xFF}, "heart") },
		"alert":  func() image.Image { return makeIcon(color.NRGBA{0xDC, 0x26, 0x26, 0xFF}, "!") },
		"people": func() image.Image { return makeIcon(color.NRGBA{0x10, 0xA3, 0x7F, 0xFF}, "people") },
		"car":    func() image.Image { return makeIcon(color.NRGBA{0xF5, 0x9E, 0x0B, 0xFF}, "car") },
		"clock":  func() image.Image { return makeIcon(color.NRGBA{0x8B, 0x5C, 0xF6, 0xFF}, "clock") },
	}[name]
	if mk == nil {
		return ""
	}
	return uiImage("icon_"+name+".png", mk)
}

// makeIcon: a coloured disc with a simple white glyph.
func makeIcon(bg color.NRGBA, glyph string) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	disc(img, 32, 32, 30, color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF})
	disc(img, 32, 32, 27, bg)
	w := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	switch glyph {
	case "i":
		disc(img, 32, 19, 4, w)
		fillRect(img, 28, 27, 36, 47, w)
	case "!":
		fillRect(img, 28, 14, 36, 38, w)
		disc(img, 32, 46, 4, w)
	case "pin":
		disc(img, 32, 26, 12, w)
		disc(img, 32, 26, 5, bg)
		for i := 0; i < 14; i++ {
			fillRect(img, 24+i*8/14, 32+i, 40-i*8/14, 33+i, w)
		}
	case "heart":
		disc(img, 25, 26, 8, w)
		disc(img, 39, 26, 8, w)
		for i := 0; i < 16; i++ {
			fillRect(img, 17+i, 28+i, 47-i, 29+i, w)
		}
	case "people":
		disc(img, 24, 24, 6, w)
		disc(img, 40, 24, 6, w)
		fillRect(img, 16, 34, 32, 46, w)
		fillRect(img, 32, 34, 48, 46, w)
	case "car":
		fillRect(img, 14, 30, 50, 42, w)
		fillRect(img, 22, 22, 42, 30, w)
		disc(img, 22, 43, 4, bg)
		disc(img, 42, 43, 4, bg)
	case "clock":
		ring(img, 32, 32, 16, 3, w)
		fillRect(img, 31, 20, 34, 33, w)
		fillRect(img, 31, 31, 42, 34, w)
	}
	return img
}

// drawNotices: called from render() with uiMu held.
func drawNotices(f *frame, now time.Time) {
	// help box
	if helpCur != nil && now.After(helpCur.until) {
		helpCur = nil
	}
	if helpCur == nil && len(helpQ) > 0 {
		h := helpQ[0]
		helpQ = helpQ[1:]
		h.until = now.Add(time.Duration(4500+45*len(h.text)) * time.Millisecond)
		helpCur = &h
	}
	if helpCur != nil {
		const x, y, sz = 0.027, 0.085, 0.026 // below the health bar
		lines := wrap(helpCur.text, 34)
		w := 0.0
		for _, l := range lines {
			w = math.Max(w, textW(l, sz))
		}
		w += 0.03
		h := float64(len(lines))*sz*1.25 + 0.03
		f.panel(x, y, w, h) // the game's help box: dark navy, thin light border, white text
		for i, l := range lines {
			f.text(x+0.014, y+0.013+float64(i)*sz*1.25, sz, 0xF4F4F4FF, 0, l)
		}
	}
	// feed
	var live []feedNote
	for _, n := range feedQ {
		if now.Before(n.until) {
			live = append(live, n)
		}
	}
	feedQ = live
	y := C().FeedY
	if y == 0 {
		y = 0.30
	}
	for _, n := range live {
		const x, ah0 = 0.012, 0.075 // avatar height (screen fraction)
		aw := ah0 * 9 / 16
		lines := wrap(n.text, 40)
		if len(lines) > 3 {
			lines = lines[:3]
		}
		ah := math.Max(ah0, 0.046+float64(len(lines))*0.03)
		tw := textW(n.title, 0.024)
		for _, l := range lines {
			tw = math.Max(tw, textW(l, 0.022))
		}
		f.pill(x, y, aw+tw+0.05, ah+0.012) // the game's feed: a dark translucent rounded card
		if n.avatar != "" {
			f.image(x+0.006, y+0.006, aw, 0, 0xFF, n.avatar)
		}
		if n.badge != "" {
			bw := aw * 0.42
			f.image(x+0.006+aw-bw*0.75, y+0.006+ah-bw*16/9*0.75, bw, 0, 0xFF, n.badge)
		}
		tx := x + 0.006 + aw + 0.014
		f.textB(tx, y+0.013, 0.024, 0xCFCFCFFF, 0, n.title)
		for i, l := range lines {
			f.text(tx, y+0.046+float64(i)*0.03, 0.022, 0xC2C2C2FF, 0, l)
		}
		y += ah + 0.022
	}
}

func (f *frame) image(x, y, w, h float64, alpha uint8, path string) {
	fmt.Fprintf(&f.b, "I\t%.4f\t%.4f\t%.4f\t%.4f\t%02X\t%s\n", x, y, w, h, alpha, path)
}

// ---------------------------------------------------------------- pictures

func uiDir() string { return filepath.Join(baseDir, "ui") }

// uiImage: a generated PNG in mods\ViceNet\ui (made once).
func uiImage(name string, make func() image.Image) string {
	p := filepath.Join(uiDir(), name)
	if _, err := os.Stat(p); err != nil {
		_ = os.MkdirAll(uiDir(), 0o755)
		if fh, err := os.Create(p); err == nil {
			_ = png.Encode(fh, make())
			fh.Close()
		}
	}
	return p
}

// avatarFor: the NPC's portrait cut into a circle (persistent NPCs have one), else a silhouette.
func avatarFor(id string) string {
	n := npcSnapshot(id)
	if n.Key == "" {
		if p, ok := personaByKey(id); ok {
			n = p
		}
	}
	if n.Appearance.Portrait != "" {
		src := filepath.Join(chainDir(), "portraits", n.Appearance.Portrait)
		dst := filepath.Join(uiDir(), "avatars", npcFileKey(n.Key)+".png")
		if st, err := os.Stat(dst); err == nil {
			if ss, err := os.Stat(src); err == nil && !ss.ModTime().After(st.ModTime()) {
				return dst
			}
		}
		if fh, err := os.Open(src); err == nil {
			img, _, err := image.Decode(fh)
			fh.Close()
			if err == nil {
				_ = os.MkdirAll(filepath.Dir(dst), 0o755)
				if out, err := os.Create(dst); err == nil {
					_ = png.Encode(out, circleCrop(img, 128))
					out.Close()
					return dst
				}
			}
		}
	}
	if !n.Male && n.Key != "" {
		return uiImage("avatar_f.png", func() image.Image { return makeSilhouette(false) })
	}
	return uiImage("avatar_m.png", func() image.Image { return makeSilhouette(true) })
}

func personaByKey(key string) (NPC, bool) {
	// (2.2.40) straight from the store by its key: it copied every NPC in the save for each call (with a big save,
	// the RequestAssistance check made through it held a reply to you for minutes)
	if key == "" {
		return NPC{}, false
	}
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := npcs[key]; n != nil && n.Key == key {
		return *n, true
	}
	var best *NPC
	for _, n := range npcs {
		if n.Key == key && (best == nil || n.LastSeen.After(best.LastSeen)) {
			best = n
		}
	}
	if best != nil {
		return *best, true
	}
	return NPC{}, false
}

// circleCrop: the centre square of img, scaled to size, outside the circle transparent (soft edge).
func circleCrop(img image.Image, size int) image.Image {
	b := img.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	ox, oy := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/4 // faces sit high in a portrait
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	r := float64(size) / 2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := math.Hypot(float64(x)+0.5-r, float64(y)+0.5-r)
			if d > r {
				continue
			}
			sx, sy := ox+x*side/size, oy+y*side/size
			cr, cg, cb, _ := img.At(sx, sy).RGBA()
			a := math.Min(1, r-d) * 255
			out.SetNRGBA(x, y, color.NRGBA{uint8(cr >> 8), uint8(cg >> 8), uint8(cb >> 8), uint8(a)})
		}
	}
	return out
}

func disc(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d > r+0.5 {
				continue
			}
			a := math.Min(1, r+0.5-d)
			blend(img, x, y, c, a)
		}
	}
}

func ring(img *image.NRGBA, cx, cy, r, w float64, c color.NRGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			d := math.Abs(math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - r)
			if d > w/2+0.5 {
				continue
			}
			blend(img, x, y, c, math.Min(1, w/2+0.5-d))
		}
	}
}

func fillRect(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	draw.Draw(img, image.Rect(x0, y0, x1, y1), &image.Uniform{c}, image.Point{}, draw.Over)
}

func blend(img *image.NRGBA, x, y int, c color.NRGBA, a float64) {
	if !(image.Point{x, y}.In(img.Rect)) {
		return
	}
	o := img.NRGBAAt(x, y)
	ca := float64(c.A) / 255 * a
	oa := float64(o.A) / 255
	na := ca + oa*(1-ca)
	if na <= 0 {
		return
	}
	mix := func(cv, ov uint8) uint8 { return uint8((float64(cv)*ca + float64(ov)*oa*(1-ca)) / na) }
	img.SetNRGBA(x, y, color.NRGBA{mix(c.R, o.R), mix(c.G, o.G), mix(c.B, o.B), uint8(na * 255)})
}

// The BuckMe badge: a purple disc with a white "b".
func makeBuckBadge() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	disc(img, 32, 32, 30, color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF})
	disc(img, 32, 32, 27, color.NRGBA{0x6C, 0x3B, 0xD9, 0xFF})
	white := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	fillRect(img, 21, 14, 27, 48, white)
	ring(img, 33, 38, 8, 6, white)
	return img
}

// The messages badge: a green disc with a white speech bubble.
func makeSMSBadge() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	disc(img, 32, 32, 30, color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF})
	disc(img, 32, 32, 27, color.NRGBA{0x2D, 0xB8, 0x5A, 0xFF})
	white := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	for y := 18; y <= 42; y++ { // an ellipse
		for x := 14; x <= 50; x++ {
			if math.Pow(float64(x-32)/18, 2)+math.Pow(float64(y-30)/12, 2) <= 1 {
				blend(img, x, y, white, 1)
			}
		}
	}
	for i := 0; i < 8; i++ { // the tail
		fillRect(img, 20+i/2, 40+i, 27-i/2, 41+i, white)
	}
	return img
}

// A grey contact silhouette.
func makeSilhouette(male bool) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	disc(img, 64, 64, 63, color.NRGBA{0x5A, 0x60, 0x6C, 0xFF})
	fg := color.NRGBA{0xC9, 0xCE, 0xD6, 0xFF}
	disc(img, 64, 50, 22, fg)
	for y := 78; y < 128; y++ {
		for x := 0; x < 128; x++ {
			if math.Pow(float64(x-64)/42, 2)+math.Pow(float64(y-118)/42, 2) <= 1 && math.Hypot(float64(x)-64, float64(y)-64) < 63 {
				blend(img, x, y, fg, 1)
			}
		}
	}
	if !male {
		ring(img, 64, 50, 26, 8, fg) // hair
	}
	return img
}

// plainText drops emoji and symbols the game's overlay font doesn't have.
func plainText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x2190 || (r >= 0x2010 && r <= 0x2027) {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// pill: a dark translucent card with rounded ends, like the game's feed notifications (a generated PNG,
// picked by aspect so the corners stay round), with a plain rectangle when images aren't available.
func (f *frame) pill(x, y, w, h float64) {
	if h <= 0 {
		return
	}
	asp := w / h * 16 / 9 // in pixels
	a := int(math.Round(asp))
	if a < 2 {
		a = 2
	}
	if a > 12 {
		a = 12
	}
	path := uiImage(fmt.Sprintf("card%d.png", a), func() image.Image { return roundCard(a) })
	f.image(x, y, w, h, 0xFF, path)
}

func roundCard(aspect int) image.Image {
	const H = 96
	W := H * aspect
	img := image.NewNRGBA(image.Rect(0, 0, W, H))
	r := float64(H) * 0.28
	for py := 0; py < H; py++ {
		for px := 0; px < W; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			qx := math.Min(math.Max(fx, r), float64(W)-r)
			qy := math.Min(math.Max(fy, r), float64(H)-r)
			d := math.Hypot(fx-qx, fy-qy) - r
			a := math.Max(0, math.Min(1, 0.5-d))
			img.SetNRGBA(px, py, color.NRGBA{R: 24, G: 24, B: 26, A: uint8(205 * a)})
		}
	}
	return img
}

// pillText (2.2.7): the first words of a text for the phone pill (about 24 characters, cut at a word), "..." after.
func pillText(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	r := []rune(t)
	if len(r) <= 26 {
		return t
	}
	cut := 24
	for i := 24; i > 12; i-- {
		if r[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(r[:cut])) + "..."
}
