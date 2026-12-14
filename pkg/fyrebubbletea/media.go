package fyrebubbletea

import (
	"bytes"
	"container/list"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ImageLoadedMsg is delivered via ImageCache.WaitImageLoadedCmd() / FetchAsyncCmd()
// whenever a background `<AsyncImage>` fetch finishes, allowing standalone Bubble Tea
// programs without a tick timer to repaint immediately upon image arrival.
type ImageLoadedMsg struct {
	URL string
	Err error
}

// ImageFetcher retrieves raw image bytes for an HTTP/HTTPS URL (injectable for tests).
type ImageFetcher func(ctx context.Context, rawURL string) ([]byte, error)

type cachedImage struct {
	url   string
	img   image.Image
	bytes int
	err   string
}

// ImageCache is a bounded thread-safe LRU cache for decoded `<AsyncImage>` assets.
type ImageCache struct {
	mu           sync.Mutex
	maxEntries   int
	maxBytes     int
	currentBytes int
	items        map[string]*list.Element
	order        *list.List
	inFlight     map[string]bool
	fetcher      ImageFetcher
	notifyCh     chan ImageLoadedMsg
	doneCh       chan struct{}
	closeOnce    sync.Once
	onLoaded     func(ImageLoadedMsg)
}

// NewImageCache creates an ImageCache bounded by maxEntries (default 64) and
// maxBytes (default 4 MiB).
func NewImageCache(maxEntries, maxBytes int) *ImageCache {
	if maxEntries <= 0 {
		maxEntries = 64
	}
	if maxBytes <= 0 {
		maxBytes = 4 * 1024 * 1024
	}
	return &ImageCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		items:      make(map[string]*list.Element, maxEntries),
		order:      list.New(),
		inFlight:   make(map[string]bool),
		fetcher:    defaultHTTPImageFetcher,
		notifyCh:   make(chan ImageLoadedMsg, 64),
		doneCh:     make(chan struct{}),
	}
}

// Close releases any goroutines blocked on WaitImageLoadedCmd. Safe to call multiple times.
func (c *ImageCache) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		if c.doneCh != nil {
			close(c.doneCh)
		}
	})
}

// SetOnLoaded registers an optional callback invoked whenever a background
// StartAsyncFetch completes (useful for custom event loops or tests).
func (c *ImageCache) SetOnLoaded(fn func(ImageLoadedMsg)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.onLoaded = fn
	c.mu.Unlock()
}

// WaitImageLoadedCmd returns a Bubble Tea v2 command that waits for the next
// background AsyncImage fetch completion (or cache Close) and emits ImageLoadedMsg.
func (c *ImageCache) WaitImageLoadedCmd() tea.Cmd {
	if c == nil || c.notifyCh == nil {
		return nil
	}
	ch := c.notifyCh
	done := c.doneCh
	return func() tea.Msg {
		select {
		case msg := <-ch:
			return msg
		case <-done:
			return nil
		}
	}
}

// FetchAsyncCmd returns a one-shot Bubble Tea v2 command that fetches rawURL in
// the background and returns ImageLoadedMsg when complete.
func (c *ImageCache) FetchAsyncCmd(rawURL string) tea.Cmd {
	if c == nil || rawURL == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, err := c.FetchSync(ctx, rawURL)
		return ImageLoadedMsg{URL: rawURL, Err: err}
	}
}

// Image security bounds (client-spec v1.2.0).
const (
	MaxImageDimension     = 4096
	MaxImagePixels        = MaxImageDimension * MaxImageDimension
	MaxImageDownloadBytes = 2 * 1024 * 1024
	MaxDataURLBytes       = 4 * 1024 * 1024
)

func isBlockedSSRFIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	// Block IPv4-mapped IPv6 variants explicitly.
	if v4 := ip.To4(); v4 != nil {
		// Carrier-grade NAT 100.64.0.0/10
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		// Benchmark / documentation / broadcast ranges
		if v4[0] == 0 || v4[0] >= 224 {
			return true
		}
	}
	return false
}

func validatePublicHTTPImageURL(rawURL string) (*url.URL, error) {
	clean, ok := SanitizeURL(rawURL, "", URLContextImage)
	if !ok {
		return nil, fmt.Errorf("image URL rejected by security policy")
	}
	u, err := url.Parse(clean)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("image fetch requires http/https scheme, got %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, fmt.Errorf("image fetch blocked private/local host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedSSRFIP(ip) {
		return nil, fmt.Errorf("image fetch blocked non-public IP %q", host)
	}
	return u, nil
}

var defaultImageHTTPClient = &http.Client{
	Timeout: 4 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var allowedIP net.IP
			for _, ipAddr := range ips {
				if isBlockedSSRFIP(ipAddr.IP) {
					return nil, fmt.Errorf("image fetch blocked SSRF target %s", ipAddr.IP.String())
				}
				if allowedIP == nil {
					allowedIP = ipAddr.IP
				}
			}
			if allowedIP == nil {
				return nil, fmt.Errorf("image fetch resolved no public IP for %q", host)
			}
			dialer := &net.Dialer{Timeout: 3 * time.Second}
			return dialer.DialContext(ctx, network, net.JoinHostPort(allowedIP.String(), port))
		},
		MaxIdleConns:        16,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 3 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("image fetch exceeded maximum redirects")
		}
		if _, err := validatePublicHTTPImageURL(req.URL.String()); err != nil {
			return err
		}
		return nil
	},
}

func defaultHTTPImageFetcher(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := validatePublicHTTPImageURL(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := defaultImageHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Cap download to 2 MiB to prevent unbounded terminal memory growth.
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageDownloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxImageDownloadBytes {
		return nil, fmt.Errorf("image download exceeds %d byte limit", MaxImageDownloadBytes)
	}
	return data, nil
}

// decodeBoundedImage inspects image header dimensions via image.DecodeConfig
// BEFORE decoding pixel data, preventing decompression/dimension bombs (>4096x4096).
func decodeBoundedImage(data []byte) (image.Image, int, error) {
	if len(data) == 0 {
		return nil, 0, fmt.Errorf("empty image payload")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, 0, fmt.Errorf("invalid image dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > MaxImageDimension || cfg.Height > MaxImageDimension || int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, 0, fmt.Errorf("image dimensions %dx%d exceed %dx%d safety cap", cfg.Width, cfg.Height, MaxImageDimension, MaxImageDimension)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > MaxImageDimension || h > MaxImageDimension || int64(w)*int64(h) > MaxImagePixels {
		return nil, 0, fmt.Errorf("decoded image bounds %dx%d exceed %dx%d safety cap", w, h, MaxImageDimension, MaxImageDimension)
	}
	return img, w * h * 4, nil
}

// SetFetcher replaces the network fetcher used for HTTP/HTTPS `<AsyncImage>` loads.
func (c *ImageCache) SetFetcher(fn ImageFetcher) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if fn == nil {
		c.fetcher = defaultHTTPImageFetcher
	} else {
		c.fetcher = fn
	}
	c.mu.Unlock()
}

// Put stores a decoded image in the LRU cache.
func (c *ImageCache) Put(rawURL string, img image.Image, byteCost int, errMsg string) {
	if c == nil || rawURL == "" {
		return
	}
	if byteCost <= 0 && img != nil {
		b := img.Bounds()
		byteCost = b.Dx() * b.Dy() * 4
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[rawURL]; ok {
		old := el.Value.(*cachedImage)
		c.currentBytes -= old.bytes
		old.img = img
		old.bytes = byteCost
		old.err = errMsg
		c.currentBytes += byteCost
		c.order.MoveToFront(el)
	} else {
		ent := &cachedImage{url: rawURL, img: img, bytes: byteCost, err: errMsg}
		c.items[rawURL] = c.order.PushFront(ent)
		c.currentBytes += byteCost
	}
	c.evictLocked()
}

// Get retrieves a cached image (or cached failure message) for rawURL.
func (c *ImageCache) Get(rawURL string) (image.Image, string, bool) {
	if c == nil || rawURL == "" {
		return nil, "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[rawURL]; ok {
		c.order.MoveToFront(el)
		ent := el.Value.(*cachedImage)
		return ent.img, ent.err, true
	}
	return nil, "", false
}

// FetchSync synchronously fetches, decodes, and caches rawURL (handles `data:` URLs and HTTP).
func (c *ImageCache) FetchSync(ctx context.Context, rawURL string) (image.Image, error) {
	if img, errMsg, ok := c.Get(rawURL); ok {
		if errMsg != "" {
			return nil, fmt.Errorf("%s", errMsg)
		}
		return img, nil
	}
	cleanURL, safe := SanitizeURL(rawURL, "", URLContextImage)
	if !safe {
		err := fmt.Errorf("image URL rejected by security policy")
		c.Put(rawURL, nil, 0, err.Error())
		return nil, err
	}
	if strings.HasPrefix(strings.ToLower(cleanURL), "data:") {
		img, n, err := decodeDataURLImage(cleanURL)
		if err != nil {
			c.Put(rawURL, nil, 0, err.Error())
			return nil, err
		}
		c.Put(rawURL, img, n, "")
		return img, nil
	}
	c.mu.Lock()
	fetcher := c.fetcher
	c.mu.Unlock()
	if fetcher == nil {
		return nil, fmt.Errorf("no image fetcher configured")
	}
	data, err := fetcher(ctx, cleanURL)
	if err != nil {
		c.Put(rawURL, nil, 0, err.Error())
		return nil, err
	}
	img, byteCost, err := decodeBoundedImage(data)
	if err != nil {
		c.Put(rawURL, nil, 0, err.Error())
		return nil, err
	}
	c.Put(rawURL, img, byteCost, "")
	return img, nil
}

// StartAsyncFetch launches a deduplicated background fetch for rawURL if not cached,
// signaling WaitImageLoadedCmd() and any registered SetOnLoaded callback on completion.
func (c *ImageCache) StartAsyncFetch(rawURL string) {
	if c == nil || rawURL == "" {
		return
	}
	c.mu.Lock()
	if _, ok := c.items[rawURL]; ok || c.inFlight[rawURL] {
		c.mu.Unlock()
		return
	}
	c.inFlight[rawURL] = true
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, err := c.FetchSync(ctx, rawURL)
		c.mu.Lock()
		delete(c.inFlight, rawURL)
		cb := c.onLoaded
		ch := c.notifyCh
		c.mu.Unlock()

		msg := ImageLoadedMsg{URL: rawURL, Err: err}
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
		if cb != nil {
			cb(msg)
		}
	}()
}

// Clear empties the image cache (called on critical memory pressure).
func (c *ImageCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.items = make(map[string]*list.Element, c.maxEntries)
	c.order.Init()
	c.currentBytes = 0
	c.mu.Unlock()
}

// ShrinkHalf evicts the oldest half of cached images (called on warning memory pressure).
func (c *ImageCache) ShrinkHalf() {
	if c == nil {
		return
	}
	c.mu.Lock()
	target := c.order.Len() / 2
	for c.order.Len() > target {
		back := c.order.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*cachedImage)
		delete(c.items, ent.url)
		c.currentBytes -= ent.bytes
		c.order.Remove(back)
	}
	if c.currentBytes < 0 {
		c.currentBytes = 0
	}
	c.mu.Unlock()
}

// Len returns the number of currently cached images.
func (c *ImageCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

func (c *ImageCache) evictLocked() {
	for (c.order.Len() > c.maxEntries || c.currentBytes > c.maxBytes) && c.order.Len() > 1 {
		back := c.order.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*cachedImage)
		delete(c.items, ent.url)
		c.currentBytes -= ent.bytes
		c.order.Remove(back)
	}
	if c.currentBytes < 0 {
		c.currentBytes = 0
	}
}

func decodeDataURLImage(raw string) (image.Image, int, error) {
	if len(raw) > MaxDataURLBytes {
		return nil, 0, fmt.Errorf("data URL exceeds %d byte limit", MaxDataURLBytes)
	}
	if _, ok := SanitizeURL(raw, "", URLContextImage); !ok {
		return nil, 0, fmt.Errorf("data URL rejected by image security policy")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, 0, fmt.Errorf("malformed data URL")
	}
	meta := strings.ToLower(raw[:comma])
	payload := strings.TrimSpace(raw[comma+1:])
	if !strings.Contains(meta, ";base64") {
		return nil, 0, fmt.Errorf("only base64 data:image URLs are supported")
	}
	if len(payload) > MaxDataURLBytes {
		return nil, 0, fmt.Errorf("base64 image payload exceeds %d byte limit", MaxDataURLBytes)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, 0, err
	}
	return decodeBoundedImage(decoded)
}

// RenderImageToTerminal converts img into a cols x rows terminal visual using
// half-block truecolor (`▀`) when unicode & color are enabled, or an ASCII
// luminance ramp (` .:-=+*#%@`) in monochrome / ASCII terminals.
func RenderImageToTerminal(img image.Image, cols, rows int, mono, unicode bool, mode string) string {
	if img == nil || cols <= 0 || rows <= 0 {
		return ""
	}
	if cols > 256 {
		cols = 256
	}
	if rows > 128 {
		rows = 128
	}
	b := img.Bounds()
	srcW := b.Dx()
	srcH := b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return ""
	}

	sample := func(nx, ny float64) (r, g, bl, a uint8) {
		sx := b.Min.X + int(nx*float64(srcW-1))
		sy := b.Min.Y + int(ny*float64(srcH-1))
		if sx < b.Min.X {
			sx = b.Min.X
		}
		if sx >= b.Max.X {
			sx = b.Max.X - 1
		}
		if sy < b.Min.Y {
			sy = b.Min.Y
		}
		if sy >= b.Max.Y {
			sy = b.Max.Y - 1
		}
		cr, cg, cb, ca := img.At(sx, sy).RGBA()
		return uint8(cr >> 8), uint8(cg >> 8), uint8(cb >> 8), uint8(ca >> 8)
	}

	useASCII := mono || !unicode || strings.EqualFold(mode, "ascii")
	lines := make([]string, rows)

	if useASCII {
		const ramp = " .:-=+*#%@"
		for y := 0; y < rows; y++ {
			var sb strings.Builder
			ny := float64(y) / float64(maxInt(1, rows-1))
			for x := 0; x < cols; x++ {
				nx := float64(x) / float64(maxInt(1, cols-1))
				r, g, bl, a := sample(nx, ny)
				if a < 16 {
					sb.WriteByte(' ')
					continue
				}
				lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)
				idx := int(math.Round((lum / 255.0) * float64(len(ramp)-1)))
				if idx < 0 {
					idx = 0
				}
				if idx >= len(ramp) {
					idx = len(ramp) - 1
				}
				sb.WriteByte(ramp[idx])
			}
			lines[y] = sb.String()
		}
		return strings.Join(lines, "\n")
	}

	// Half-block truecolor: 2 vertical samples per terminal cell (`▀`).
	pxH := rows * 2
	for row := 0; row < rows; row++ {
		var sb strings.Builder
		nyTop := float64(row*2) / float64(maxInt(1, pxH-1))
		nyBot := float64(row*2+1) / float64(maxInt(1, pxH-1))
		for col := 0; col < cols; col++ {
			nx := float64(col) / float64(maxInt(1, cols-1))
			tr, tg, tb, ta := sample(nx, nyTop)
			br, bg, bb, ba := sample(nx, nyBot)
			if ta < 16 && ba < 16 {
				sb.WriteByte(' ')
				continue
			}
			topHex := fmt.Sprintf("#%02X%02X%02X", tr, tg, tb)
			botHex := fmt.Sprintf("#%02X%02X%02X", br, bg, bb)
			if ta < 16 {
				sb.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(botHex)).Render("▄"))
			} else if ba < 16 {
				sb.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(topHex)).Render("▀"))
			} else {
				sb.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(topHex)).Background(lipgloss.Color(botHex)).Render("▀"))
			}
		}
		lines[row] = sb.String()
	}
	return strings.Join(lines, "\n")
}

// MARK: - System Icon Catalog (`<Image systemName="..."/>`)

type iconGlyph struct {
	unicode string
	ascii   string
}

var systemIconCatalog = map[string]iconGlyph{
	"star":                      {"☆", "[*]"},
	"star.fill":                 {"★", "[*]"},
	"heart":                     {"♡", "<3"},
	"heart.fill":                {"♥", "<3"},
	"checkmark":                 {"✓", "[v]"},
	"checkmark.circle":          {"✔", "[OK]"},
	"checkmark.circle.fill":     {"✔", "[OK]"},
	"xmark":                     {"✕", "[x]"},
	"xmark.circle":              {"✖", "[X]"},
	"xmark.circle.fill":         {"✖", "[X]"},
	"exclamationmark.triangle":  {"⚠", "[!]"},
	"info.circle":               {"ℹ", "[i]"},
	"questionmark.circle":       {"?", "[?]"},
	"gear":                      {"⚙", "[*]"},
	"gearshape":                 {"⚙", "[*]"},
	"magnifyingglass":           {"⌕", "[/]"},
	"bell":                      {"🔔", "[!]"},
	"bell.fill":                 {"🔔", "[!]"},
	"doc.text":                  {"📄", "[=]"},
	"folder":                    {"📁", "[D]"},
	"folder.fill":               {"📁", "[D]"},
	"cloud":                     {"☁", "(C)"},
	"cloud.fill":                {"☁", "(C)"},
	"wifi":                      {"◉", "[W]"},
	"wifi.slash":                {"⊘", "[X]"},
	"bolt":                      {"⚡", "[Z]"},
	"bolt.fill":                 {"⚡", "[Z]"},
	"terminal":                  {"⌘", ">_"},
	"cpu":                       {"▣", "[#]"},
	"network":                   {"◎", "(N)"},
	"lock":                      {"🔒", "[L]"},
	"lock.fill":                 {"🔒", "[L]"},
	"lock.open":                 {"🔓", "[U]"},
	"play":                      {"▶", ">"},
	"play.fill":                 {"▶", ">"},
	"pause":                     {"⏸", "||"},
	"pause.fill":                {"⏸", "||"},
	"stop.fill":                 {"■", "[]"},
	"arrow.clockwise":           {"↻", "@"},
	"arrow.left":                {"←", "<-"},
	"arrow.right":               {"→", "->"},
	"arrow.up":                  {"↑", "^"},
	"arrow.down":                {"↓", "v"},
	"photo":                     {"🖼", "[IMG]"},
	"chart.bar":                 {"▁▃▆", "[|||]"},
	"sparkles":                  {"✦", "*"},
	"flame":                     {"◆", "*"},
	"flame.fill":                {"◆", "*"},
	"person":                    {"◉", "(o)"},
	"person.fill":               {"◉", "(o)"},
	"trash":                     {"⌫", "[del]"},
	"plus":                      {"+", "+"},
	"minus":                     {"−", "-"},
	"copy":                      {"❐", "[cp]"},
	"doc.on.doc":                {"❐", "[cp]"},
}

// ResolveSystemIcon maps an SF Symbol / semantic icon name to its Unicode or ASCII glyph.
func ResolveSystemIcon(systemName string, unicode bool) string {
	key := strings.ToLower(strings.TrimSpace(systemName))
	if g, ok := systemIconCatalog[key]; ok {
		if unicode {
			return g.unicode
		}
		return g.ascii
	}
	if unicode {
		return "◇"
	}
	return "[*]"
}

func renderImageBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	// If `src` or `url` is specified on `<Image>`, delegate to `<AsyncImage>`.
	if attrOr(node, "src", attrOr(node, "url", "")) != "" {
		return renderAsyncImageBlock(node, ctx, maxWidth)
	}
	pal := ctx.palette
	sysName := attrOr(node, "systemName", attrOr(node, "name", ""))
	alt := SanitizeTerminalText(attrOr(node, "alt", attrOr(node, "label", "")), true)
	glyph := ResolveSystemIcon(sysName, pal.unicode)

	base := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
	if cStr := attrOr(node, "color", ""); cStr != "" {
		if c, ok := parseColorValue(cStr); ok {
			base = pal.applyFg(base, c)
		}
	}
	style, _ := resolveNodeStyle(node, base, ctx)
	rendered := style.Render(glyph)
	if alt != "" {
		rendered += " " + pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(alt)
	}
	return renderedBlock{text: lipgloss.NewStyle().MaxWidth(maxWidth).Render(rendered)}
}

func renderAsyncImageBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	sa := NewSafeAttributes(node, ctx)

	attrName := "src"
	if _, ok := node.Attr("src"); !ok {
		attrName = "url"
	}
	rawURL, safe := sa.URL(attrName, ctx.BaseURL, true)
	alt := SanitizeTerminalText(attrOr(node, "alt", "Image"), true)
	placeholder := SanitizeTerminalText(attrOr(node, "placeholder", "Loading "+alt+"…"), true)
	mode := attrOr(node, "mode", "halfblock")

	cols := sa.Int("width", minInt(maxWidth-4, 24), 4, maxInt(4, maxWidth-4))
	rows := sa.Int("height", 6, 2, 24)

	var img image.Image
	var loadErr string
	if safe && rawURL != "" {
		cache := ctx.ImageCache
		if cache == nil {
			cache = defaultGlobalImageCache
		}
		if strings.HasPrefix(strings.ToLower(rawURL), "data:") {
			decoded, err := cache.FetchSync(context.Background(), rawURL)
			if err != nil {
				loadErr = err.Error()
			} else {
				img = decoded
			}
		} else {
			if cachedImg, errMsg, ok := cache.Get(rawURL); ok {
				img = cachedImg
				loadErr = errMsg
			} else {
				cache.StartAsyncFetch(rawURL)
			}
		}
	} else {
		loadErr = "invalid or missing image URL"
	}

	base := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1)
	base = pal.applyBorderFg(base, pal.border)
	style, _ := resolveNodeStyle(node, base, ctx)
	innerW := maxInt(8, maxWidth-style.GetHorizontalBorderSize()-style.GetHorizontalPadding())

	var content string
	switch {
	case img != nil:
		renderedImg := RenderImageToTerminal(img, cols, rows, pal.mono, pal.unicode, mode)
		if alt != "" {
			capStyle := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted)
			content = renderedImg + "\n" + capStyle.Width(minInt(innerW, maxInt(cols, 12))).Render(alt)
		} else {
			content = renderedImg
		}
	case loadErr != "":
		icon := ResolveSystemIcon("photo", pal.unicode)
		content = pal.applyFg(lipgloss.NewStyle().Faint(true).Width(innerW), pal.fgMuted).Render(fmt.Sprintf("%s %s (%s)", icon, alt, SanitizeTerminalText(loadErr, true)))
	default:
		icon := ResolveSystemIcon("photo", pal.unicode)
		content = pal.applyFg(lipgloss.NewStyle().Faint(true).Width(innerW), pal.info).Render(fmt.Sprintf("%s %s", icon, placeholder))
	}

	return renderedBlock{text: style.MaxWidth(maxWidth).Render(content)}
}

var defaultGlobalImageCache = NewImageCache(64, 4*1024*1024)

// MARK: - Tick-Based Numeric Transitions (Honoring ReducedMotion)

type numericTransitionState struct {
	current   float64
	target    float64
	lastTick  int
	hasValue  bool
}

// NumericTransitionTracker smoothly interpolates numeric widget values across
// animation ticks, snapping immediately when `Profile.ReducedMotion` is enabled.
type NumericTransitionTracker struct {
	mu     sync.Mutex
	states map[string]*numericTransitionState
}

// NewNumericTransitionTracker creates a new NumericTransitionTracker.
func NewNumericTransitionTracker() *NumericTransitionTracker {
	return &NumericTransitionTracker{
		states: make(map[string]*numericTransitionState),
	}
}

// Step advances nodeID's displayed value toward target at tick. When reducedMotion
// is true, returns target immediately.
func (t *NumericTransitionTracker) Step(nodeID fyrebridge.NodeID, target float64, tick int, reducedMotion bool) float64 {
	if nodeID == 0 {
		return target
	}
	return t.StepKey(fmt.Sprintf("node:%d", nodeID), target, tick, reducedMotion)
}

// StepKey advances key's displayed value toward target at tick (using stable DOM
// `id` keys so transitions survive full reloads). When reducedMotion is true,
// snaps immediately to target.
func (t *NumericTransitionTracker) StepKey(key string, target float64, tick int, reducedMotion bool) float64 {
	if t == nil || key == "" || reducedMotion {
		if t != nil && key != "" {
			t.mu.Lock()
			t.states[key] = &numericTransitionState{current: target, target: target, lastTick: tick, hasValue: true}
			t.mu.Unlock()
		}
		return target
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.states[key]
	if !ok || !st.hasValue {
		t.states[key] = &numericTransitionState{current: target, target: target, lastTick: tick, hasValue: true}
		return target
	}
	st.target = target
	dt := tick - st.lastTick
	if dt < 0 {
		dt = 0
	}
	if dt > 0 {
		// Smooth exponential approach (~35% per tick, snapping once within 0.05).
		alpha := 1.0 - math.Pow(0.65, float64(dt))
		st.current += (st.target - st.current) * alpha
		if math.Abs(st.target-st.current) < 0.05 {
			st.current = st.target
		}
		st.lastTick = tick
	}
	return st.current
}

// transitionKeyForNode prefers a stable DOM `id` attribute over transient NodeID
// so smooth animations persist even across full document reloads.
func transitionKeyForNode(node *fyrebridge.SubtreeNode) string {
	if node == nil {
		return ""
	}
	if domID, ok := node.Attr("id"); ok && strings.TrimSpace(domID) != "" {
		return "id:" + strings.TrimSpace(domID)
	}
	if node.ID != 0 {
		return fmt.Sprintf("node:%d", node.ID)
	}
	return ""
}

// Reset clears all tracked transitions.
func (t *NumericTransitionTracker) Reset() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.states = make(map[string]*numericTransitionState)
	t.mu.Unlock()
}

// MakeDemoGradientPNGBytes generates a crisp deterministic PNG image in memory
// (useful for showcase `/media` and unit tests without external network calls).
func MakeDemoGradientPNGBytes(w, h int) []byte {
	if w <= 0 {
		w = 24
	}
	if h <= 0 {
		h = 12
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8((x * 255) / maxInt(1, w-1))
			g := uint8((y * 220) / maxInt(1, h-1))
			b := uint8(245 - (x*180)/maxInt(1, w-1))
			// Add a bright diagonal diamond accent in the center.
			dx := math.Abs(float64(x) - float64(w)/2.0)
			dy := math.Abs(float64(y) - float64(h)/2.0)
			if dx/float64(w)+dy/float64(h) < 0.25 {
				r, g, b = 255, 215, 70
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
