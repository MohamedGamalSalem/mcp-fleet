package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
)

func TestComputerNew(t *testing.T) {
	if c := NewComputer(false); c != nil {
		t.Fatalf("NewComputer(false) = %v, want nil", c)
	}
	c := NewComputer(true)
	if c == nil {
		t.Fatal("NewComputer(true) = nil, want non-nil")
	}

	var nilComp *Computer
	if _, err := nilComp.Screenshot(context.Background(), ComputerScreenshotRequest{}); err == nil {
		t.Fatal("nil Computer.Screenshot succeeded, want error")
	}
	if _, err := nilComp.Action(context.Background(), ComputerActionRequest{Action: "click"}); err == nil {
		t.Fatal("nil Computer.Action succeeded, want error")
	}
}

func TestComputerValidateAction(t *testing.T) {
	valid := []struct {
		name     string
		req      ComputerActionRequest
		wantMods []string
	}{
		{name: "click", req: ComputerActionRequest{Action: "click", X: 420, Y: 180}},
		{name: "negative_coords", req: ComputerActionRequest{Action: "click", X: -200, Y: -106}},
		{name: "double_click", req: ComputerActionRequest{Action: "double_click", X: 10, Y: 20}},
		{name: "right_click", req: ComputerActionRequest{Action: "right_click", X: 10, Y: 20}},
		{name: "move", req: ComputerActionRequest{Action: "move", X: 5, Y: 6}},
		{name: "drag", req: ComputerActionRequest{Action: "drag", X: 10, Y: 20, ToX: 100, ToY: 200}},
		{name: "scroll", req: ComputerActionRequest{Action: "scroll", DX: 0, DY: -5}},
		{name: "type", req: ComputerActionRequest{Action: "type", Text: "hello world"}},
		{name: "key_with_mods", req: ComputerActionRequest{
			Action:    "key",
			Key:       "return",
			Modifiers: []string{"Command", "SHIFT", "control", "Option", "cmd", "meta", "super"},
		}, wantMods: []string{"cmd", "shift", "ctrl", "alt"}},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			var got ComputerActionRequest
			c := &Computer{
				actionFn: func(_ context.Context, req ComputerActionRequest) error {
					got = req
					return nil
				},
			}
			res, err := c.Action(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("Action(%s) error: %v", tc.name, err)
			}
			if !res.OK || res.Content != "ok" {
				t.Fatalf("Action(%s) = %+v, want OK/ok", tc.name, res)
			}
			if tc.wantMods != nil {
				if strings.Join(got.Modifiers, ",") != strings.Join(tc.wantMods, ",") {
					t.Fatalf("normalized modifiers = %v, want %v", got.Modifiers, tc.wantMods)
				}
			}
		})
	}

	invalid := []struct {
		name string
		req  ComputerActionRequest
	}{
		{name: "empty_action", req: ComputerActionRequest{}},
		{name: "unknown_action", req: ComputerActionRequest{Action: "triple_click"}},
		{name: "unknown_modifier", req: ComputerActionRequest{Action: "click", Modifiers: []string{"hyper"}}},
		{name: "type_empty", req: ComputerActionRequest{Action: "type", Text: ""}},
		{name: "type_too_long", req: ComputerActionRequest{Action: "type", Text: strings.Repeat("a", maxComputerTypeBytes+1)}},
		{name: "type_nul", req: ComputerActionRequest{Action: "type", Text: "abc\x00def"}},
		{name: "key_empty", req: ComputerActionRequest{Action: "key", Key: ""}},
		{name: "key_too_long", req: ComputerActionRequest{Action: "key", Key: strings.Repeat("x", maxComputerKeyBytes+1)}},
		{name: "key_control_newline", req: ComputerActionRequest{Action: "key", Key: "a\n"}},
		{name: "key_control_esc", req: ComputerActionRequest{Action: "key", Key: "\x1b"}},
		{name: "key_control_nul", req: ComputerActionRequest{Action: "key", Key: "\x00"}},
		{name: "x_too_large", req: ComputerActionRequest{Action: "click", X: maxComputerCoord + 1}},
		{name: "y_too_small", req: ComputerActionRequest{Action: "click", Y: -maxComputerCoord - 1}},
		{name: "to_x_too_large", req: ComputerActionRequest{Action: "drag", ToX: maxComputerCoord + 1}},
		{name: "to_y_too_small", req: ComputerActionRequest{Action: "drag", ToY: -maxComputerCoord - 1}},
		{name: "dx_too_large", req: ComputerActionRequest{Action: "scroll", DX: maxComputerScroll + 1}},
		{name: "dy_too_small", req: ComputerActionRequest{Action: "scroll", DY: -maxComputerScroll - 1}},
	}

	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := ValidateAction(tc.req); err == nil {
				t.Fatalf("ValidateAction(%s) succeeded, want error", tc.name)
			}
			called := false
			c := &Computer{
				actionFn: func(_ context.Context, _ ComputerActionRequest) error {
					called = true
					return nil
				},
			}
			if _, err := c.Action(context.Background(), tc.req); err == nil {
				t.Fatalf("Action(%s) succeeded, want error", tc.name)
			}
			if called {
				t.Fatalf("actionFn was called for invalid request %s", tc.name)
			}
		})
	}
}

func TestComputerTypeErrorScrubsSecret(t *testing.T) {
	secret := "hunter2-super-secret"
	c := &Computer{
		actionFn: func(_ context.Context, req ComputerActionRequest) error {
			return errors.New("osascript failed while typing " + req.Text + ": denied")
		},
	}
	_, err := c.Action(context.Background(), ComputerActionRequest{Action: "type", Text: secret})
	if err == nil {
		t.Fatal("Action(type) succeeded, want error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("Action(type) error leaked secret: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("Action(type) error missing [redacted] marker: %q", err.Error())
	}
}

func TestComputerValidateScreenshot(t *testing.T) {
	c := &Computer{
		captureFn: func(_ context.Context, req ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{
				Data:          []byte{0xff, 0xd8, 0xff},
				MIME:          "image/jpeg",
				Width:         req.MaxWidth,
				Height:        100,
				LogicalWidth:  1920,
				LogicalHeight: 1080,
				Display:       req.Display,
			}, nil
		},
	}

	if err := ValidateScreenshot(ComputerScreenshotRequest{Display: -1}); err == nil {
		t.Fatal("ValidateScreenshot negative display succeeded, want error")
	}
	if err := ValidateScreenshot(ComputerScreenshotRequest{MaxWidth: -10}); err == nil {
		t.Fatal("ValidateScreenshot negative max_width succeeded, want error")
	}
	if err := ValidateScreenshot(ComputerScreenshotRequest{Display: 0, MaxWidth: 1280}); err != nil {
		t.Fatalf("ValidateScreenshot valid error: %v", err)
	}
	if _, err := c.Screenshot(context.Background(), ComputerScreenshotRequest{Display: -1}); err == nil {
		t.Fatal("negative display succeeded, want error")
	}
	if _, err := c.Screenshot(context.Background(), ComputerScreenshotRequest{MaxWidth: -10}); err == nil {
		t.Fatal("negative max_width succeeded, want error")
	}

	res, err := c.Screenshot(context.Background(), ComputerScreenshotRequest{Display: 0, MaxWidth: 99999})
	if err != nil {
		t.Fatalf("capped max_width failed: %v", err)
	}
	var meta struct {
		Width int `json:"width"`
	}
	if err := json.Unmarshal([]byte(res.Content), &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if meta.Width != maxComputerWidth {
		t.Fatalf("capped MaxWidth = %d, want %d", meta.Width, maxComputerWidth)
	}
}

func TestComputerApprovalDetail(t *testing.T) {
	if got := (ComputerScreenshotRequest{Display: 0}).ApprovalDetail(); got != "display=0" {
		t.Fatalf("screenshot detail = %q, want %q", got, "display=0")
	}
	if got := (ComputerScreenshotRequest{Display: 1, MaxWidth: 1280}).ApprovalDetail(); got != "display=1 max_width=1280" {
		t.Fatalf("screenshot detail = %q, want %q", got, "display=1 max_width=1280")
	}

	cases := []struct {
		req  ComputerActionRequest
		want string
	}{
		{
			req:  ComputerActionRequest{Action: "click", X: 420, Y: 180},
			want: "click (420, 180)",
		},
		{
			req:  ComputerActionRequest{Action: "drag", X: 10, Y: 20, ToX: 100, ToY: 200},
			want: "drag (10,20)->(100,200)",
		},
		{
			req:  ComputerActionRequest{Action: "scroll", DX: 0, DY: -5},
			want: "scroll (0,-5)",
		},
		{
			req:  ComputerActionRequest{Action: "type", Text: "super-secret-1"},
			want: "type (14 chars)",
		},
		{
			req:  ComputerActionRequest{Action: "key", Key: "return", Modifiers: []string{"cmd"}},
			want: "key return [cmd]",
		},
	}
	for _, tc := range cases {
		if got := tc.req.ApprovalDetail(); got != tc.want {
			t.Errorf("ApprovalDetail(%+v) = %q, want %q", tc.req, got, tc.want)
		}
	}

	// Ensure raw typed text is never leaked and control/ANSI sequences are stripped.
	secret := "my-top-secret-password!"
	typeDetail := (ComputerActionRequest{Action: "type", Text: secret}).ApprovalDetail()
	if strings.Contains(typeDetail, "secret") || strings.Contains(typeDetail, "password") {
		t.Fatalf("type ApprovalDetail leaked raw text: %q", typeDetail)
	}

	evil := ComputerActionRequest{
		Action:    "\x1b[31mkey\x1b[0m\r\n",
		Key:       "\x1b]0;spoof\x07\u202ereturn\u200f\x00\x1b[2J\n",
		Modifiers: []string{"\x1b[1m\u202ecmd\x1b[0m\t\r"},
	}
	detail := evil.ApprovalDetail()
	if detail != "key return [cmd]" {
		t.Fatalf("sanitized ApprovalDetail = %q, want %q", detail, "key return [cmd]")
	}
	for _, r := range detail {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Fatalf("ApprovalDetail contains control/format rune %q in %q", r, detail)
		}
	}

	longToken := strings.Repeat("a", maxApprovalRunes+50)
	if got := sanitizeApprovalText(longToken); utf8.RuneCountInString(got) != maxApprovalRunes {
		t.Fatalf("sanitizeApprovalText length = %d, want %d", utf8.RuneCountInString(got), maxApprovalRunes)
	}
}

func TestComputerScreenshot(t *testing.T) {
	payload := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}
	c := &Computer{
		captureFn: func(_ context.Context, req ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{
				Data:          payload,
				MIME:          "image/jpeg",
				Width:         1280,
				Height:        720,
				LogicalWidth:  2560,
				LogicalHeight: 1440,
				OriginX:       2560,
				OriginY:       -106,
				Display:       req.Display,
			}, nil
		},
	}

	res, err := c.Screenshot(context.Background(), ComputerScreenshotRequest{Display: 1, MaxWidth: 1280})
	if err != nil {
		t.Fatalf("Screenshot error: %v", err)
	}
	if !res.OK {
		t.Fatal("Screenshot OK = false")
	}
	if res.ImageMIME != "image/jpeg" {
		t.Fatalf("ImageMIME = %q, want image/jpeg", res.ImageMIME)
	}
	if !bytes.Equal(res.Image, payload) {
		t.Fatalf("Image bytes mismatch")
	}
	var meta struct {
		Width         int `json:"width"`
		Height        int `json:"height"`
		LogicalWidth  int `json:"logical_width"`
		LogicalHeight int `json:"logical_height"`
		OriginX       int `json:"origin_x"`
		OriginY       int `json:"origin_y"`
		Display       int `json:"display"`
	}
	if err := json.Unmarshal([]byte(res.Content), &meta); err != nil {
		t.Fatalf("unmarshal Content %q: %v", res.Content, err)
	}
	if meta.Width != 1280 || meta.Height != 720 || meta.LogicalWidth != 2560 || meta.LogicalHeight != 1440 || meta.OriginX != 2560 || meta.OriginY != -106 || meta.Display != 1 {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// Rejects oversized image (> limits.MaxImage).
	oversized := &Computer{
		captureFn: func(_ context.Context, _ ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{
				Data: make([]byte, limits.MaxImage+1),
				MIME: "image/jpeg",
			}, nil
		},
	}
	if _, err := oversized.Screenshot(context.Background(), ComputerScreenshotRequest{}); err == nil {
		t.Fatal("oversized Screenshot succeeded, want error")
	}

	// Rejects empty image.
	empty := &Computer{
		captureFn: func(_ context.Context, _ ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{Data: nil, MIME: "image/jpeg"}, nil
		},
	}
	if _, err := empty.Screenshot(context.Background(), ComputerScreenshotRequest{}); err == nil {
		t.Fatal("empty Screenshot succeeded, want error")
	}

	// Propagates capture error.
	wantErr := errors.New("permission denied")
	failing := &Computer{
		captureFn: func(_ context.Context, _ ComputerScreenshotRequest) (screenCapture, error) {
			return screenCapture{}, wantErr
		},
	}
	if _, err := failing.Screenshot(context.Background(), ComputerScreenshotRequest{}); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
}

func makeSyntheticNoiseRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Fast deterministic xorshift32 noise so JPEG cannot compress trivially.
	var s uint32 = 0x12345678
	for i := 0; i < len(img.Pix); i += 4 {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		img.Pix[i+0] = byte(s)
		img.Pix[i+1] = byte(s >> 8)
		img.Pix[i+2] = byte(s >> 16)
		img.Pix[i+3] = 0xff
	}
	return img
}

func TestEncodeScreenImage(t *testing.T) {
	large := makeSyntheticNoiseRGBA(3000, 2000)

	data, mime, w, h, err := encodeScreenImage(large, 1280)
	if err != nil {
		t.Fatalf("encodeScreenImage(3000x2000, 1280) error: %v", err)
	}
	if mime != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", mime)
	}
	if w != 1280 || h != 853 {
		t.Fatalf("dimensions = %dx%d, want 1280x853", w, h)
	}
	if len(data) == 0 || len(data) > limits.MaxImage {
		t.Fatalf("encoded size = %d, want (0, %d]", len(data), limits.MaxImage)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpeg.DecodeConfig: %v", err)
	}
	if cfg.Width != w || cfg.Height != h {
		t.Fatalf("decoded jpeg size = %dx%d, want %dx%d", cfg.Width, cfg.Height, w, h)
	}

	// Unbounded maxWidth on high-entropy 3000x2000 must still fit <= limits.MaxImage
	// via quality reduction and adaptive downscaling.
	data2, mime2, w2, h2, err := encodeScreenImage(large, 0)
	if err != nil {
		t.Fatalf("encodeScreenImage(3000x2000, 0) error: %v", err)
	}
	if mime2 != "image/jpeg" {
		t.Fatalf("mime2 = %q, want image/jpeg", mime2)
	}
	if len(data2) == 0 || len(data2) > limits.MaxImage {
		t.Fatalf("adaptive encoded size = %d, want (0, %d]", len(data2), limits.MaxImage)
	}
	if w2 <= 0 || h2 <= 0 {
		t.Fatalf("invalid adaptive dimensions %dx%d", w2, h2)
	}

	// Small image smaller than maxWidth keeps original dimensions.
	small := makeSyntheticNoiseRGBA(400, 300)
	_, _, sw, sh, err := encodeScreenImage(small, 1280)
	if err != nil {
		t.Fatalf("encodeScreenImage(400x300, 1280) error: %v", err)
	}
	if sw != 400 || sh != 300 {
		t.Fatalf("small dimensions = %dx%d, want 400x300", sw, sh)
	}
}

func TestComputerConcurrency(t *testing.T) {
	var inFlight atomic.Int32
	var overlaps atomic.Int32

	c := &Computer{
		actionFn: func(_ context.Context, _ ComputerActionRequest) error {
			if inFlight.Add(1) > 1 {
				overlaps.Add(1)
			}
			time.Sleep(2 * time.Millisecond)
			inFlight.Add(-1)
			return nil
		},
		captureFn: func(_ context.Context, _ ComputerScreenshotRequest) (screenCapture, error) {
			if inFlight.Add(1) > 1 {
				overlaps.Add(1)
			}
			time.Sleep(2 * time.Millisecond)
			inFlight.Add(-1)
			return screenCapture{
				Data:   []byte{0xff, 0xd8, 0xff},
				MIME:   "image/jpeg",
				Width:  10,
				Height: 10,
			}, nil
		},
	}

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var err error
			if id%3 == 0 {
				_, err = c.Screenshot(context.Background(), ComputerScreenshotRequest{})
			} else {
				_, err = c.Action(context.Background(), ComputerActionRequest{Action: "move", X: id, Y: id})
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent call failed: %v", err)
	}
	if overlaps.Load() != 0 {
		t.Fatalf("detected %d overlapping executions, expected strict serialization", overlaps.Load())
	}
}
