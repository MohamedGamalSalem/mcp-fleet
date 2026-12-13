package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

const (
	maxComputerTypeBytes = 4096
	maxComputerKeyBytes  = 32
	maxComputerWidth     = 8192
	maxComputerCoord     = 65535
	maxComputerScroll    = 1000
	maxApprovalRunes     = 256
)

// ComputerScreenshotRequest matches the arguments of computer_screenshot.
type ComputerScreenshotRequest struct {
	Display  int `json:"display"`
	MaxWidth int `json:"max_width"`
}

// ComputerActionRequest matches the arguments of computer_action.
type ComputerActionRequest struct {
	Action    string   `json:"action"`
	X         int      `json:"x"`
	Y         int      `json:"y"`
	ToX       int      `json:"to_x"`
	ToY       int      `json:"to_y"`
	DX        int      `json:"dx"`
	DY        int      `json:"dy"`
	Text      string   `json:"text"`
	Key       string   `json:"key"`
	Modifiers []string `json:"modifiers"`
}

type screenCapture struct {
	Data          []byte
	MIME          string
	Width         int
	Height        int
	LogicalWidth  int
	LogicalHeight int
	OriginX       int
	OriginY       int
	Display       int
}

// Computer serializes desktop screenshots and input actions on one machine.
type Computer struct {
	mu        sync.Mutex
	captureFn func(ctx context.Context, req ComputerScreenshotRequest) (screenCapture, error)
	actionFn  func(ctx context.Context, req ComputerActionRequest) error
}

// NewComputer returns nil when computer use is disabled.
func NewComputer(enabled bool) *Computer {
	if !enabled {
		return nil
	}
	return &Computer{
		captureFn: platformScreenshot,
		actionFn:  platformAction,
	}
}

// ApprovalDetail returns a concise summary for operator approval prompts.
func (req ComputerScreenshotRequest) ApprovalDetail() string {
	if req.MaxWidth > 0 {
		return fmt.Sprintf("display=%d max_width=%d", req.Display, req.MaxWidth)
	}
	return fmt.Sprintf("display=%d", req.Display)
}

// ApprovalDetail returns a sanitized summary with no control characters and no
// raw typed text.
func (req ComputerActionRequest) ApprovalDetail() string {
	action := sanitizeApprovalText(strings.TrimSpace(req.Action))
	if action == "" {
		action = "unknown"
	}
	mods := formatApprovalModifiers(req.Modifiers)
	switch action {
	case "click", "double_click", "right_click", "move":
		return fmt.Sprintf("%s (%d, %d)%s", action, req.X, req.Y, mods)
	case "drag":
		return fmt.Sprintf("drag (%d,%d)->(%d,%d)%s", req.X, req.Y, req.ToX, req.ToY, mods)
	case "scroll":
		if req.X != 0 || req.Y != 0 {
			return fmt.Sprintf("scroll (%d,%d) at (%d,%d)%s", req.DX, req.DY, req.X, req.Y, mods)
		}
		return fmt.Sprintf("scroll (%d,%d)%s", req.DX, req.DY, mods)
	case "type":
		n := utf8.RuneCountInString(req.Text)
		return fmt.Sprintf("type (%d chars)%s", n, mods)
	case "key":
		key := sanitizeApprovalText(req.Key)
		if key == "" {
			key = "?"
		}
		return fmt.Sprintf("key %s%s", key, mods)
	default:
		return action + mods
	}
}

func formatApprovalModifiers(mods []string) string {
	if len(mods) == 0 {
		return ""
	}
	var clean []string
	for _, m := range mods {
		s := sanitizeApprovalText(strings.ToLower(strings.TrimSpace(m)))
		if s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	return " [" + strings.Join(clean, "+") + "]"
}

// sanitizeApprovalText removes ANSI escape sequences, control characters, and
// Unicode format/Bidi characters so approval prompts cannot spoof terminal output.
func sanitizeApprovalText(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), maxApprovalRunes))
	n := 0
	for i := 0; i < len(s) && n < maxApprovalRunes; {
		if s[i] == 0x1b {
			i = skipANSISequence(s, i)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func skipANSISequence(s string, i int) int {
	if i+1 >= len(s) {
		return i + 1
	}
	switch s[i+1] {
	case '[': // CSI: ESC [ ... final byte 0x40..0x7E
		j := i + 2
		for j < len(s) {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return j + 1
			}
			j++
		}
		return len(s)
	case ']': // OSC: ESC ] ... BEL or ESC \
		j := i + 2
		for j < len(s) {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return len(s)
	default:
		return i + 2
	}
}

// ValidateScreenshot checks screenshot arguments before approval gating or capture.
func ValidateScreenshot(req ComputerScreenshotRequest) error {
	return validateScreenshot(&req)
}

// ValidateAction checks action arguments before approval gating or dispatch.
func ValidateAction(req ComputerActionRequest) error {
	_, err := validateAction(req)
	return err
}

func validateScreenshot(req *ComputerScreenshotRequest) error {
	if req.Display < 0 {
		return fmt.Errorf("display must be >= 0")
	}
	if req.MaxWidth < 0 {
		return fmt.Errorf("max_width must be >= 0")
	}
	if req.MaxWidth > maxComputerWidth {
		req.MaxWidth = maxComputerWidth
	}
	return nil
}

func validateCoord(name string, v int) error {
	if v < -maxComputerCoord || v > maxComputerCoord {
		return fmt.Errorf("%s=%d out of range [%d, %d]", name, v, -maxComputerCoord, maxComputerCoord)
	}
	return nil
}

func validateScroll(name string, v int) error {
	if v < -maxComputerScroll || v > maxComputerScroll {
		return fmt.Errorf("%s=%d out of range [%d, %d]", name, v, -maxComputerScroll, maxComputerScroll)
	}
	return nil
}

func validateAction(req ComputerActionRequest) (ComputerActionRequest, error) {
	switch req.Action {
	case "click", "double_click", "right_click", "move", "drag", "scroll", "type", "key":
	default:
		return ComputerActionRequest{}, fmt.Errorf("unsupported computer action %q", req.Action)
	}

	for _, c := range []struct {
		name string
		val  int
	}{
		{"x", req.X},
		{"y", req.Y},
		{"to_x", req.ToX},
		{"to_y", req.ToY},
	} {
		if err := validateCoord(c.name, c.val); err != nil {
			return ComputerActionRequest{}, err
		}
	}
	if err := validateScroll("dx", req.DX); err != nil {
		return ComputerActionRequest{}, err
	}
	if err := validateScroll("dy", req.DY); err != nil {
		return ComputerActionRequest{}, err
	}

	if len(req.Modifiers) > 0 {
		seen := make(map[string]struct{}, len(req.Modifiers))
		norm := make([]string, 0, len(req.Modifiers))
		for _, m := range req.Modifiers {
			canon, ok := canonicalModifier(m)
			if !ok {
				return ComputerActionRequest{}, fmt.Errorf("unknown modifier %q", m)
			}
			if _, dup := seen[canon]; !dup {
				seen[canon] = struct{}{}
				norm = append(norm, canon)
			}
		}
		req.Modifiers = norm
	}

	switch req.Action {
	case "type":
		if req.Text == "" {
			return ComputerActionRequest{}, errors.New("type requires non-empty text")
		}
		if len(req.Text) > maxComputerTypeBytes {
			return ComputerActionRequest{}, fmt.Errorf("type text exceeds %d bytes", maxComputerTypeBytes)
		}
		if strings.ContainsRune(req.Text, 0) {
			return ComputerActionRequest{}, errors.New("type text must not contain NUL bytes")
		}
	case "key":
		if req.Key == "" {
			return ComputerActionRequest{}, errors.New("key requires non-empty key")
		}
		if len(req.Key) > maxComputerKeyBytes {
			return ComputerActionRequest{}, fmt.Errorf("key name exceeds %d bytes", maxComputerKeyBytes)
		}
		for _, r := range req.Key {
			if unicode.IsControl(r) {
				return ComputerActionRequest{}, errors.New("key name must not contain control characters")
			}
		}
	}

	return req, nil
}

func canonicalModifier(m string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "shift":
		return "shift", true
	case "ctrl", "control":
		return "ctrl", true
	case "alt", "option":
		return "alt", true
	case "cmd", "meta", "super", "command":
		return "cmd", true
	default:
		return "", false
	}
}

// Screenshot captures a display and returns JPEG bytes with display metadata.
func (c *Computer) Screenshot(ctx context.Context, req ComputerScreenshotRequest) (protocol.ToolResult, error) {
	if c == nil {
		return protocol.ToolResult{}, errors.New("computer use is not enabled")
	}
	if err := validateScreenshot(&req); err != nil {
		return protocol.ToolResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	fn := c.captureFn
	if fn == nil {
		fn = platformScreenshot
	}
	cap, err := fn(ctx, req)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	if len(cap.Data) == 0 {
		return protocol.ToolResult{}, errors.New("screenshot returned empty image")
	}
	if len(cap.Data) > limits.MaxImage {
		return protocol.ToolResult{}, fmt.Errorf("screenshot image exceeds limit (%d > %d bytes)", len(cap.Data), limits.MaxImage)
	}
	if cap.MIME == "" {
		return protocol.ToolResult{}, errors.New("screenshot missing image MIME type")
	}

	meta, err := json.Marshal(struct {
		Width         int `json:"width"`
		Height        int `json:"height"`
		LogicalWidth  int `json:"logical_width"`
		LogicalHeight int `json:"logical_height"`
		OriginX       int `json:"origin_x"`
		OriginY       int `json:"origin_y"`
		Display       int `json:"display"`
	}{
		Width:         cap.Width,
		Height:        cap.Height,
		LogicalWidth:  cap.LogicalWidth,
		LogicalHeight: cap.LogicalHeight,
		OriginX:       cap.OriginX,
		OriginY:       cap.OriginY,
		Display:       cap.Display,
	})
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return protocol.ToolResult{
		OK:        true,
		Content:   string(meta),
		Image:     cap.Data,
		ImageMIME: cap.MIME,
	}, nil
}

// Action validates and dispatches one mouse or keyboard input event.
func (c *Computer) Action(ctx context.Context, req ComputerActionRequest) (protocol.ToolResult, error) {
	if c == nil {
		return protocol.ToolResult{}, errors.New("computer use is not enabled")
	}
	norm, err := validateAction(req)
	if err != nil {
		return protocol.ToolResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	fn := c.actionFn
	if fn == nil {
		fn = platformAction
	}
	if err := fn(ctx, norm); err != nil {
		if norm.Action == "type" && norm.Text != "" {
			err = scrubComputerSecret(err, norm.Text)
		}
		return protocol.ToolResult{}, err
	}
	return protocol.ToolResult{OK: true, Content: "ok"}, nil
}

func scrubComputerSecret(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(msg, secret, "[redacted]"))
}

// encodeScreenImage downscales img to maxWidth if needed and encodes a JPEG
// guaranteed to fit within limits.MaxImage.
func encodeScreenImage(img image.Image, maxWidth int) ([]byte, string, int, int, error) {
	if img == nil {
		return nil, "", 0, 0, errors.New("nil screenshot image")
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, "", 0, 0, errors.New("empty screenshot dimensions")
	}

	cur := img
	if maxWidth > 0 && w > maxWidth {
		dstW := maxWidth
		dstH := max(1, h*dstW/w)
		cur = resizeImage(cur, dstW, dstH)
		w, h = dstW, dstH
	}

	var buf bytes.Buffer
	for _, q := range []int{82, 68, 55} {
		buf.Reset()
		if err := jpeg.Encode(&buf, cur, &jpeg.Options{Quality: q}); err != nil {
			return nil, "", 0, 0, err
		}
		if buf.Len() <= limits.MaxImage {
			return append([]byte(nil), buf.Bytes()...), "image/jpeg", w, h, nil
		}
	}

	// Still above MaxImage at quality 55: step down dimensions until it fits.
	for range 8 {
		nextW := w * 3 / 4
		if nextW < 320 {
			nextW = 320
		}
		if nextW >= w {
			break
		}
		nextH := max(1, h*nextW/w)
		cur = resizeImage(cur, nextW, nextH)
		w, h = nextW, nextH

		buf.Reset()
		if err := jpeg.Encode(&buf, cur, &jpeg.Options{Quality: 55}); err != nil {
			return nil, "", 0, 0, err
		}
		if buf.Len() <= limits.MaxImage {
			return append([]byte(nil), buf.Bytes()...), "image/jpeg", w, h, nil
		}
	}

	return nil, "", 0, 0, fmt.Errorf("encoded screenshot exceeds limit (%d > %d bytes)", buf.Len(), limits.MaxImage)
}

// resizeImage performs pure-Go bilinear resampling into an RGBA image.
func resizeImage(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()

	// Fast path over contiguous RGBA/NRGBA pixel buffers starting at origin (0,0).
	var srcPix []byte
	var srcStride int
	if sb.Min == (image.Point{}) {
		switch s := src.(type) {
		case *image.RGBA:
			srcPix = s.Pix
			srcStride = s.Stride
		case *image.NRGBA:
			srcPix = s.Pix
			srcStride = s.Stride
		}
	}
	if srcPix == nil {
		rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
		draw.Draw(rgba, rgba.Bounds(), src, sb.Min, draw.Src)
		srcPix = rgba.Pix
		srcStride = rgba.Stride
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xScale := float64(srcW) / float64(dstW)
	yScale := float64(srcH) / float64(dstH)
	maxSX := srcW - 1
	maxSY := srcH - 1

	for dy := range dstH {
		sy := (float64(dy)+0.5)*yScale - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		if y0 > maxSY {
			y0 = maxSY
		}
		y1 := y0 + 1
		if y1 > maxSY {
			y1 = maxSY
		}
		fy := sy - float64(y0)
		wy0 := 1 - fy
		wy1 := fy

		row0 := y0 * srcStride
		row1 := y1 * srcStride
		dRow := dy * dst.Stride

		for dx := range dstW {
			sx := (float64(dx)+0.5)*xScale - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			if x0 > maxSX {
				x0 = maxSX
			}
			x1 := x0 + 1
			if x1 > maxSX {
				x1 = maxSX
			}
			fx := sx - float64(x0)
			wx0 := 1 - fx
			wx1 := fx

			w00 := wx0 * wy0
			w10 := wx1 * wy0
			w01 := wx0 * wy1
			w11 := wx1 * wy1

			i00 := row0 + x0*4
			i10 := row0 + x1*4
			i01 := row1 + x0*4
			i11 := row1 + x1*4
			di := dRow + dx*4

			dst.Pix[di+0] = uint8(float64(srcPix[i00+0])*w00 + float64(srcPix[i10+0])*w10 + float64(srcPix[i01+0])*w01 + float64(srcPix[i11+0])*w11 + 0.5)
			dst.Pix[di+1] = uint8(float64(srcPix[i00+1])*w00 + float64(srcPix[i10+1])*w10 + float64(srcPix[i01+1])*w01 + float64(srcPix[i11+1])*w11 + 0.5)
			dst.Pix[di+2] = uint8(float64(srcPix[i00+2])*w00 + float64(srcPix[i10+2])*w10 + float64(srcPix[i01+2])*w01 + float64(srcPix[i11+2])*w11 + 0.5)
			dst.Pix[di+3] = 0xff
		}
	}
	return dst
}
