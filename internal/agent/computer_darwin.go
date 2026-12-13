//go:build darwin

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type darwinDisplay struct {
	OriginX int `json:"origin_x"`
	OriginY int `json:"origin_y"`
	Width   int `json:"width"`
	Height  int `json:"height"`
}

const darwinDisplaysScript = `
ObjC.import("AppKit");
ObjC.import("CoreGraphics");
const mainID = $.CGMainDisplayID();
const screens = $.NSScreen.screens;
const list = [];
for (let i = 0; i < screens.count; i++) {
  const s = screens.objectAtIndex(i);
  const id = s.deviceDescription.objectForKey("NSScreenNumber").unsignedIntValue;
  const b = $.CGDisplayBounds(id);
  const item = {
    main: id === mainID,
    origin_x: Math.round(b.origin.x),
    origin_y: Math.round(b.origin.y),
    width: Math.round(b.size.width),
    height: Math.round(b.size.height)
  };
  if (item.main) {
    list.unshift(item);
  } else {
    list.push(item);
  }
}
JSON.stringify(list);
`

// darwinActionScript reads every parameter from FLEET_CU_* environment
// variables rather than interpolating untrusted text into JavaScript source.
const darwinActionScript = `
ObjC.import("Foundation");
ObjC.import("CoreGraphics");
ObjC.import("ApplicationServices");

if (!$.AXIsProcessTrusted()) {
  throw new Error("macOS Accessibility permission is required for computer_action (System Settings -> Privacy & Security -> Accessibility)");
}

const env = $.NSProcessInfo.processInfo.environment;
function envStr(k) {
  const v = env.objectForKey(k);
  return v ? String(ObjC.unwrap(v)) : "";
}
function envInt(k) {
  const s = envStr(k);
  if (!s) return 0;
  const n = parseInt(s, 10);
  return Number.isNaN(n) ? 0 : n;
}

const action = envStr("FLEET_CU_ACTION");
const x = envInt("FLEET_CU_X");
const y = envInt("FLEET_CU_Y");
const toX = envInt("FLEET_CU_TOX");
const toY = envInt("FLEET_CU_TOY");
const dx = envInt("FLEET_CU_DX");
const dy = envInt("FLEET_CU_DY");
const text = envStr("FLEET_CU_TEXT");
const key = envStr("FLEET_CU_KEY");
const modsRaw = envStr("FLEET_CU_MODS");
const mods = modsRaw ? modsRaw.split(",").filter(Boolean) : [];

let cgFlags = 0;
const seMods = [];
for (const m of mods) {
  switch (m) {
    case "shift":
      cgFlags |= Number($.kCGEventFlagMaskShift);
      seMods.push("shift down");
      break;
    case "ctrl":
      cgFlags |= Number($.kCGEventFlagMaskControl);
      seMods.push("control down");
      break;
    case "alt":
      cgFlags |= Number($.kCGEventFlagMaskAlternate);
      seMods.push("option down");
      break;
    case "cmd":
      cgFlags |= Number($.kCGEventFlagMaskCommand);
      seMods.push("command down");
      break;
  }
}

function pause(sec) {
  $.NSThread.sleepForTimeInterval(sec);
}

function postMouse(evType, px, py, btn, clickState, flags) {
  const ev = $.CGEventCreateMouseEvent(null, evType, $.CGPointMake(px, py), btn);
  if (!ev) {
    throw new Error("CGEventCreateMouseEvent failed");
  }
  if (clickState > 0) {
    $.CGEventSetIntegerValueField(ev, $.kCGMouseEventClickState, clickState);
  }
  if (flags !== 0) {
    $.CGEventSetFlags(ev, flags);
  }
  $.CGEventPost($.kCGHIDEventTap, ev);
}

const keyCodes = {
  return: 36,
  enter: 36,
  tab: 48,
  space: 49,
  backspace: 51,
  delete: 117,
  escape: 53,
  esc: 53,
  left: 123,
  right: 124,
  down: 125,
  up: 126,
  home: 115,
  end: 119,
  pageup: 116,
  pagedown: 121,
  f1: 122,
  f2: 120,
  f3: 99,
  f4: 118,
  f5: 96,
  f6: 97,
  f7: 98,
  f8: 100,
  f9: 101,
  f10: 109,
  f11: 103,
  f12: 111
};

switch (action) {
  case "click":
    postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonLeft, 0, cgFlags);
    pause(0.01);
    postMouse($.kCGEventLeftMouseDown, x, y, $.kCGMouseButtonLeft, 1, cgFlags);
    pause(0.015);
    postMouse($.kCGEventLeftMouseUp, x, y, $.kCGMouseButtonLeft, 1, cgFlags);
    break;

  case "double_click":
    postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonLeft, 0, cgFlags);
    pause(0.01);
    postMouse($.kCGEventLeftMouseDown, x, y, $.kCGMouseButtonLeft, 1, cgFlags);
    pause(0.01);
    postMouse($.kCGEventLeftMouseUp, x, y, $.kCGMouseButtonLeft, 1, cgFlags);
    pause(0.02);
    postMouse($.kCGEventLeftMouseDown, x, y, $.kCGMouseButtonLeft, 2, cgFlags);
    pause(0.01);
    postMouse($.kCGEventLeftMouseUp, x, y, $.kCGMouseButtonLeft, 2, cgFlags);
    break;

  case "right_click":
    postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonRight, 0, cgFlags);
    pause(0.01);
    postMouse($.kCGEventRightMouseDown, x, y, $.kCGMouseButtonRight, 1, cgFlags);
    pause(0.015);
    postMouse($.kCGEventRightMouseUp, x, y, $.kCGMouseButtonRight, 1, cgFlags);
    break;

  case "move":
    postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonLeft, 0, cgFlags);
    break;

  case "drag": {
    postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonLeft, 0, cgFlags);
    pause(0.01);
    postMouse($.kCGEventLeftMouseDown, x, y, $.kCGMouseButtonLeft, 1, cgFlags);
    pause(0.02);
    const steps = 5;
    for (let i = 1; i <= steps; i++) {
      const ix = x + (toX - x) * (i / steps);
      const iy = y + (toY - y) * (i / steps);
      postMouse($.kCGEventLeftMouseDragged, ix, iy, $.kCGMouseButtonLeft, 0, cgFlags);
      pause(0.01);
    }
    postMouse($.kCGEventLeftMouseUp, toX, toY, $.kCGMouseButtonLeft, 1, cgFlags);
    break;
  }

  case "scroll": {
    if (x !== 0 || y !== 0) {
      postMouse($.kCGEventMouseMoved, x, y, $.kCGMouseButtonLeft, 0, 0);
      pause(0.01);
    }
    // CoreGraphics horizontal wheel uses positive=left; negate so positive dx scrolls right like Windows.
    const sev = $.CGEventCreateScrollWheelEvent2(null, $.kCGScrollEventUnitLine, 2, dy, -dx, 0);
    if (!sev) {
      throw new Error("CGEventCreateScrollWheelEvent2 failed");
    }
    if (cgFlags !== 0) {
      $.CGEventSetFlags(sev, cgFlags);
    }
    $.CGEventPost($.kCGHIDEventTap, sev);
    break;
  }

  case "type": {
    const se = Application("System Events");
    const opts = seMods.length > 0 ? { using: seMods } : null;
    const lines = text.split(/\r\n|\r|\n/);
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].length > 0) {
        if (opts) {
          se.keystroke(lines[i], opts);
        } else {
          se.keystroke(lines[i]);
        }
      }
      if (i + 1 < lines.length) {
        se.keyCode(36);
      }
    }
    break;
  }

  case "key": {
    const se = Application("System Events");
    const opts = seMods.length > 0 ? { using: seMods } : null;
    const lower = key.toLowerCase();
    if (Object.prototype.hasOwnProperty.call(keyCodes, lower)) {
      if (opts) {
        se.keyCode(keyCodes[lower], opts);
      } else {
        se.keyCode(keyCodes[lower]);
      }
    } else if (Array.from(key).length === 1) {
      if (opts) {
        se.keystroke(key, opts);
      } else {
        se.keystroke(key);
      }
    } else {
      throw new Error("unsupported key: " + key);
    }
    break;
  }

  default:
    throw new Error("unsupported action: " + action);
}
`

func darwinDisplays(ctx context.Context) ([]darwinDisplay, error) {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", darwinDisplaysScript)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("query macOS displays: %s", msg)
	}
	var displays []darwinDisplay
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &displays); err != nil {
		return nil, fmt.Errorf("parse macOS displays: %w", err)
	}
	if len(displays) == 0 {
		return nil, fmt.Errorf("no active macOS displays found")
	}
	return displays, nil
}

func platformScreenshot(ctx context.Context, req ComputerScreenshotRequest) (screenCapture, error) {
	displays, err := darwinDisplays(ctx)
	if err != nil {
		return screenCapture{}, err
	}
	if req.Display >= len(displays) {
		return screenCapture{}, fmt.Errorf("display %d not found (%d active)", req.Display, len(displays))
	}
	disp := displays[req.Display]

	dir, err := os.MkdirTemp("", "fleet-cap-*")
	if err != nil {
		return screenCapture{}, fmt.Errorf("create temp capture dir: %w", err)
	}
	defer os.RemoveAll(dir)

	outPath := filepath.Join(dir, "screen.png")
	rectArg := fmt.Sprintf("%d,%d,%d,%d", disp.OriginX, disp.OriginY, disp.Width, disp.Height)
	args := []string{"-x", "-t", "png", "-R" + rectArg, outPath}
	cmd := exec.CommandContext(ctx, "screencapture", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return screenCapture{}, fmt.Errorf("screencapture failed (check macOS Screen Recording permission in System Settings -> Privacy & Security -> Screen Recording): %s", msg)
		}
		return screenCapture{}, fmt.Errorf("screencapture failed (check macOS Screen Recording permission in System Settings -> Privacy & Security -> Screen Recording): %w", err)
	}

	f, err := os.Open(outPath)
	if err != nil {
		return screenCapture{}, fmt.Errorf("screencapture produced no output (check macOS Screen Recording permission in System Settings -> Privacy & Security -> Screen Recording): %w", err)
	}
	defer f.Close()

	img, err := png.Decode(f)
	if err != nil {
		return screenCapture{}, fmt.Errorf("decode macOS screenshot: %w", err)
	}

	// Resize Retina 2x captures down to logical 1x points by default so image
	// pixels match computer_action coordinates 1:1.
	targetWidth := disp.Width
	if req.MaxWidth > 0 && (targetWidth == 0 || req.MaxWidth < targetWidth) {
		targetWidth = req.MaxWidth
	}
	data, mime, w, h, err := encodeScreenImage(img, targetWidth)
	if err != nil {
		return screenCapture{}, err
	}

	return screenCapture{
		Data:          data,
		MIME:          mime,
		Width:         w,
		Height:        h,
		LogicalWidth:  disp.Width,
		LogicalHeight: disp.Height,
		OriginX:       disp.OriginX,
		OriginY:       disp.OriginY,
		Display:       req.Display,
	}, nil
}

func platformAction(ctx context.Context, req ComputerActionRequest) error {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", darwinActionScript)
	cmd.Env = buildDarwinActionEnv(os.Environ(), req)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return fmt.Errorf("macOS computer action failed: %w", err)
		}
		if strings.Contains(msg, "macOS Accessibility permission is required") {
			return fmt.Errorf("macOS Accessibility permission is required for computer_action (System Settings -> Privacy & Security -> Accessibility)")
		}
		return fmt.Errorf("macOS computer action failed: %s", msg)
	}
	return nil
}

func buildDarwinActionEnv(base []string, req ComputerActionRequest) []string {
	env := make([]string, 0, len(base)+10)
	for _, kv := range base {
		if strings.HasPrefix(kv, "FLEET_CU_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"FLEET_CU_ACTION="+req.Action,
		"FLEET_CU_X="+strconv.Itoa(req.X),
		"FLEET_CU_Y="+strconv.Itoa(req.Y),
		"FLEET_CU_TOX="+strconv.Itoa(req.ToX),
		"FLEET_CU_TOY="+strconv.Itoa(req.ToY),
		"FLEET_CU_DX="+strconv.Itoa(req.DX),
		"FLEET_CU_DY="+strconv.Itoa(req.DY),
		"FLEET_CU_TEXT="+req.Text,
		"FLEET_CU_KEY="+req.Key,
		"FLEET_CU_MODS="+strings.Join(req.Modifiers, ","),
	)
}
