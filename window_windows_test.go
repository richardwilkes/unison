// Copyright (c) 2021-2027 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package unison

import (
	"testing"

	canvassurface "github.com/richardwilkes/canvas/surface"
	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/unison/enums/mod"
	"github.com/richardwilkes/unison/internal/w32"
	"golang.org/x/sys/windows"
)

// TestW32MouseCaptureTransition is the regression test for the missing SetCapture/ReleaseCapture handling: without
// capture, Windows stops delivering mouse-move once the cursor leaves the client area during a drag and never delivers
// a button-up that happens outside, leaving stuck button state. The window procedure drives SetCapture/ReleaseCapture
// from this transition function, so it must acquire on the first press, hold across additional presses and partial
// releases, and release only when the last button goes up. The release is performed before the final button-up is
// delivered rather than after, so that a nested event loop started by the handler runs without the capture held.
func TestW32MouseCaptureTransition(t *testing.T) {
	c := check.New(t)
	for i, one := range []struct {
		expected w32CaptureOp
		wParam   w32.WPARAM
		down     bool
		captured bool
	}{
		// First button press acquires the capture. The wParam of a down message already includes the flag of the
		// button just pressed.
		{expected: w32CaptureAcquire, down: true, captured: false, wParam: w32.MK_LBUTTON},
		// A second button pressed while the capture is held changes nothing.
		{expected: w32CaptureKeep, down: true, captured: true, wParam: w32.MK_LBUTTON | w32.MK_RBUTTON},
		// Releasing one button while another remains down keeps the capture. The wParam of an up message no longer
		// includes the flag of the button just released.
		{expected: w32CaptureKeep, down: false, captured: true, wParam: w32.MK_RBUTTON},
		// Releasing the last button releases the capture.
		{expected: w32CaptureRelease, down: false, captured: true, wParam: 0},
		// Every button type holds the capture on its own.
		{expected: w32CaptureKeep, down: false, captured: true, wParam: w32.MK_LBUTTON},
		{expected: w32CaptureKeep, down: false, captured: true, wParam: w32.MK_MBUTTON},
		{expected: w32CaptureKeep, down: false, captured: true, wParam: w32.MK_XBUTTON1},
		{expected: w32CaptureKeep, down: false, captured: true, wParam: w32.MK_XBUTTON2},
		// A release arriving after the capture was lost (e.g. taken by OLE's drag-drop loop) must not call
		// ReleaseCapture, since that would drop a capture now legitimately held elsewhere.
		{expected: w32CaptureKeep, down: false, captured: false, wParam: 0},
		// A press while the capture is somehow already held does not re-acquire.
		{expected: w32CaptureKeep, down: true, captured: true, wParam: w32.MK_LBUTTON},
	} {
		c.Equal(one.expected, w32MouseCaptureTransition(one.down, one.captured, one.wParam), "case %d", i)
	}
}

// TestW32AnyMouseButtonDown verifies that only the five mouse button MK_* flags count as a held button. Modifier key
// flags (MK_SHIFT is 0x0004, MK_CONTROL is 0x0008) and the XBUTTON identifier in the high word of an XBUTTON message's
// wParam must be ignored, since treating those as held buttons would keep the capture forever.
func TestW32AnyMouseButtonDown(t *testing.T) {
	c := check.New(t)
	c.False(w32AnyMouseButtonDown(0))
	c.True(w32AnyMouseButtonDown(w32.MK_LBUTTON))
	c.True(w32AnyMouseButtonDown(w32.MK_RBUTTON))
	c.True(w32AnyMouseButtonDown(w32.MK_MBUTTON))
	c.True(w32AnyMouseButtonDown(w32.MK_XBUTTON1))
	c.True(w32AnyMouseButtonDown(w32.MK_XBUTTON2))
	c.True(w32AnyMouseButtonDown(w32.MK_LBUTTON | w32.MK_XBUTTON2))
	c.False(w32AnyMouseButtonDown(0x0004 | 0x0008))                // MK_SHIFT | MK_CONTROL
	c.False(w32AnyMouseButtonDown(w32.WPARAM(w32.XBUTTON2) << 16)) // high word of WM_XBUTTONUP
	c.True(w32AnyMouseButtonDown(w32.WPARAM(w32.XBUTTON1)<<16 | 0x04 | w32.MK_MBUTTON))
}

// TestW32WindowDPI is the regression test for the unguarded GetDpiForWindow call in nativeBackingScale: GetDpiForWindow
// only exists as of the Windows 10 Anniversary Update, and calling a missing lazy proc panics, so on older builds the
// helper must invoke only the monitor-DPI fallback and never touch the GetDpiForWindow path (and vice versa on newer
// builds, where the fallback must stay untouched). A failed query reporting zero must yield the default 96 DPI rather
// than propagate a zero that callers would turn into a division by zero.
func TestW32WindowDPI(t *testing.T) {
	c := check.New(t)
	panics := func() uint32 {
		t.Error("called the DPI query that must not be invoked on this build")
		return 0
	}
	returns := func(dpi uint32) func() uint32 {
		return func() uint32 { return dpi }
	}
	// Anniversary Update or later: GetDpiForWindow is used and the monitor fallback is never called.
	c.Equal(uint32(144), w32WindowDPI(true, returns(144), panics))
	// Older builds: only the monitor fallback runs, since GetDpiForWindow does not exist and would panic.
	c.Equal(uint32(120), w32WindowDPI(false, panics, returns(120)))
	// A zero result from either path maps to the default DPI instead of poisoning scale factors.
	c.Equal(uint32(96), w32WindowDPI(true, returns(0), panics))
	c.Equal(uint32(96), w32WindowDPI(false, panics, returns(0)))
}

// TestW32MouseMessagePoint verifies that the client coordinates packed into a mouse message's lParam are sign-extended
// from 16 bits. While the mouse is captured, positions outside the client area are delivered, and those above or to
// the left of it are negative; the previous unsigned decode turned a drag to (-5, -1) into (65531, 65535).
func TestW32MouseMessagePoint(t *testing.T) {
	c := check.New(t)
	pack := func(x, y int16) w32.LPARAM {
		return w32.LPARAM(uint32(uint16(y))<<16 | uint32(uint16(x)))
	}
	c.Equal(geom.NewPoint(0, 0), w32MouseMessagePoint(pack(0, 0)))
	c.Equal(geom.NewPoint(200, 100), w32MouseMessagePoint(pack(200, 100)))
	c.Equal(geom.NewPoint(-5, -1), w32MouseMessagePoint(pack(-5, -1)))
	c.Equal(geom.NewPoint(-32768, 32767), w32MouseMessagePoint(pack(-32768, 32767)))
	// Bits above the low 32 must not leak in: lParam is 64 bits wide on 64-bit Windows and the system does not
	// guarantee the upper half is zero. (The conversion truncates the high bits away on a 32-bit build, where the
	// case degenerates to the plain negative-coordinate check above.)
	hiBits := ^uint64(0)
	hiBits <<= 32
	c.Equal(geom.NewPoint(-5, -1), w32MouseMessagePoint(w32.LPARAM(hiBits)|pack(-5, -1)))
}

// TestW32KeyEvents verifies the translation of key messages into logical key events, in particular that the
// PrintScreen press/release pair is synthesized only from the KEYUP. Physical keyboards deliver only WM_KEYUP for
// PrintScreen, but injected input (SendInput, remote-desktop stacks, automation) delivers both messages; the previous
// code synthesized the pair on each, double-triggering any PrintScreen-bound action.
func TestW32KeyEvents(t *testing.T) {
	c := check.New(t)
	// Ordinary keys pass through one-for-one in both directions.
	c.Equal([]w32KeyEvent{{key: KeyA, pressed: true}}, w32KeyEvents(KeyA, 'A', true))
	c.Equal([]w32KeyEvent{{key: KeyA}}, w32KeyEvents(KeyA, 'A', false))
	// A shift press passes through; a shift release fans out to both shift keys.
	c.Equal([]w32KeyEvent{{key: KeyLShift, pressed: true}}, w32KeyEvents(KeyLShift, w32.VK_SHIFT, true))
	c.Equal([]w32KeyEvent{{key: KeyLShift}, {key: KeyRShift}}, w32KeyEvents(KeyRShift, w32.VK_SHIFT, false))
	// PrintScreen: nothing on KEYDOWN, the synthesized press/release pair on KEYUP.
	c.Nil(w32KeyEvents(KeyPrintScreen, w32.VK_SNAPSHOT, true))
	c.Equal([]w32KeyEvent{{key: KeyPrintScreen, pressed: true}, {key: KeyPrintScreen}},
		w32KeyEvents(KeyPrintScreen, w32.VK_SNAPSHOT, false))
}

// TestW32ApplyFrameInsets verifies that frame insets are applied in the space each part of a window rect actually
// lives in: window positions are raw global pixels while window sizes are logical, 1x-scale units. The insets used to
// be scaled down wholesale and handed to Rect.Inset, which moved the position by too little at any monitor scale above
// 100%, so ContentRectForFrameRect(FrameRect()) disagreed with ContentRect() and every ContentRect/SetContentRect
// round trip (Pack, for one) walked the window across the screen by insets×(scale−1) pixels.
func TestW32ApplyFrameInsets(t *testing.T) {
	c := check.New(t)
	// A typical 200% monitor: an 8px border with a 31px title bar, all in raw pixels.
	insets := geom.NewInsets(31, 8, 8, 8)
	scale := geom.NewPoint(2, 2)

	// The frame rect of a window whose client area starts at raw (108, 131) and is 800x600 raw pixels, i.e. 400x300
	// logical units.
	content := geom.NewRect(108, 131, 400, 300)
	frame := w32ApplyFrameInsets(content, insets, scale, false)
	// The origin backs up by the full raw inset, while the size grows by the logical equivalent of the 16 raw pixels
	// of horizontal frame and 39 raw pixels of vertical frame.
	c.Equal(geom.NewRect(100, 100, 408, 319.5), frame)

	// Going back the other way must land exactly where it started.
	c.Equal(content, w32ApplyFrameInsets(frame, insets, scale, true))

	// At 100% scale the two spaces coincide, so the result matches a plain inset of the whole rect.
	scale = geom.NewPoint(1, 1)
	frame = w32ApplyFrameInsets(content, insets, scale, false)
	c.Equal(content.Inset(insets.Mul(-1)), frame)
	c.Equal(content, w32ApplyFrameInsets(frame, insets, scale, true))
}

// TestW32BlankCursorMasks verifies the masks used for the cursor that HideCursor installs. Win32 combines a monochrome
// cursor's masks as (screen AND andMask) XOR xorMask, so the zeroed masks previously passed produced an opaque black
// pixel rather than a hidden cursor. The buffers must also cover the WORD-aligned scanline stride that CreateCursor
// reads, not just the pixel width; the old single byte was short even for the 1x1 cursor it described.
func TestW32BlankCursorMasks(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		width    int
		height   int
		expected int
	}{
		{width: 1, height: 1, expected: 2},     // one WORD-aligned scanline
		{width: 16, height: 16, expected: 32},  // exactly one WORD per scanline
		{width: 17, height: 17, expected: 68},  // spills into a second WORD
		{width: 32, height: 32, expected: 128}, // the usual system cursor size
	} {
		andMask, xorMask := w32BlankCursorMasks(one.width, one.height)
		c.Equal(one.expected, len(andMask), "%dx%d AND mask", one.width, one.height)
		c.Equal(one.expected, len(xorMask), "%dx%d XOR mask", one.width, one.height)
		for i := range andMask {
			// AND of 1 with XOR of 0 leaves the screen pixel untouched, i.e. transparent.
			c.Equal(byte(0xFF), andMask[i], "%dx%d AND mask byte %d", one.width, one.height, i)
			c.Equal(byte(0), xorMask[i], "%dx%d XOR mask byte %d", one.width, one.height, i)
		}
	}
}

// TestW32RuneFromCharMessage verifies the WM_CHAR/WM_SYSCHAR surrogate handling. A low surrogate arriving with no
// stored high surrogate is a malformed pair and must be discarded; it used to fall through with the rune left at 0,
// delivering a spurious U+0000 to the window's and panels' RuneTyped callbacks.
func TestW32RuneFromCharMessage(t *testing.T) {
	c := check.New(t)
	var high uint16

	// An ordinary BMP character types itself.
	r, ok := w32RuneFromCharMessage(&high, false, w32.WPARAM('A'))
	c.True(ok)
	c.Equal('A', r)
	c.Equal(uint16(0), high)

	// A character outside the BMP arrives as a surrogate pair; only the second message produces a rune.
	_, ok = w32RuneFromCharMessage(&high, false, w32.WPARAM(0xD83D))
	c.False(ok, "a high surrogate alone types nothing")
	c.Equal(uint16(0xD83D), high)
	r, ok = w32RuneFromCharMessage(&high, false, w32.WPARAM(0xDE00))
	c.True(ok)
	c.Equal('\U0001F600', r)
	c.Equal(uint16(0), high)

	// A low surrogate with no stored high surrogate must be discarded rather than reported as U+0000.
	_, ok = w32RuneFromCharMessage(&high, false, w32.WPARAM(0xDE00))
	c.False(ok, "a lone low surrogate must type nothing")
	c.Equal(uint16(0), high)

	// WM_SYSCHAR is an accelerator rather than typed text, and drops any pending high surrogate.
	high = 0xD83D
	_, ok = w32RuneFromCharMessage(&high, true, w32.WPARAM('a'))
	c.False(ok, "WM_SYSCHAR must type nothing")
	c.Equal(uint16(0), high)

	// A high surrogate is still stored when it arrives as WM_SYSCHAR, matching the order Windows delivers them in.
	_, ok = w32RuneFromCharMessage(&high, true, w32.WPARAM(0xD83D))
	c.False(ok)
	c.Equal(uint16(0xD83D), high)

	// A BMP character following an unconsumed high surrogate types itself and drops the orphan.
	r, ok = w32RuneFromCharMessage(&high, false, w32.WPARAM('b'))
	c.True(ok)
	c.Equal('b', r)
	c.Equal(uint16(0), high)
}

// TestW32FrameThemeAttribute verifies the DwmSetWindowAttribute request a frame theme change turns into: the dark
// mode attribute index moved from 19 to 20 in Windows 10 build 18985, so the old index must be used before that build
// and the new one from it on, and the value stored is a BOOL that is 1 for dark and 0 for light.
func TestW32FrameThemeAttribute(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		dark            bool
		atLeastBuild    bool
		expectedAttr    uint32
		expectedEnabled int32
	}{
		{dark: true, atLeastBuild: true, expectedAttr: w32.DWMWA_USE_IMMERSIVE_DARK_MODE, expectedEnabled: 1},
		{dark: false, atLeastBuild: true, expectedAttr: w32.DWMWA_USE_IMMERSIVE_DARK_MODE, expectedEnabled: 0},
		{dark: true, atLeastBuild: false, expectedAttr: w32.DWMWA_USE_IMMERSIVE_DARK_MODE_PRE_20H1, expectedEnabled: 1},
		{dark: false, atLeastBuild: false, expectedAttr: w32.DWMWA_USE_IMMERSIVE_DARK_MODE_PRE_20H1, expectedEnabled: 0},
	} {
		var askedFor uint32
		attr, enabled := w32FrameThemeAttribute(one.dark, func(build uint32) bool {
			askedFor = build
			return one.atLeastBuild
		})
		c.Equal(uint32(w32.Windows10ImmersiveDarkModeBuild), askedFor,
			"dark=%v atLeast=%v: the build asked about should be the one the attribute was renumbered in",
			one.dark, one.atLeastBuild)
		c.Equal(one.expectedAttr, attr, "dark=%v atLeast=%v: attribute", one.dark, one.atLeastBuild)
		c.Equal(one.expectedEnabled, enabled, "dark=%v atLeast=%v: value", one.dark, one.atLeastBuild)
	}
}

// TestW32PopupWindowStyles verifies the styles a popup window is created with: a bare popup with no system menu or
// minimize box, never activated, kept off the taskbar and topmost whether or not it is marked floating, and no
// WS_EX_APPWINDOW. A tooltip window is layered and transparent as well, so that hit testing passes over it. A window of
// either kind that is not a popup keeps the ordinary styles.
func TestW32PopupWindowStyles(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}}
	popupExStyle := uint32(w32.WS_EX_NOACTIVATE | w32.WS_EX_TOOLWINDOW | w32.WS_EX_TOPMOST)
	for _, one := range []struct {
		kind    WindowKind
		exStyle uint32
	}{
		{kind: WindowKindMenu, exStyle: popupExStyle},
		{kind: WindowKindTooltip, exStyle: popupExStyle | w32.WS_EX_LAYERED | w32.WS_EX_TRANSPARENT},
	} {
		for _, floating := range []bool{false, true} {
			popup := &Window{
				wnd:          &apiWindow{},
				owner:        owner,
				kind:         one.kind,
				transient:    true,
				undecorated:  true,
				notResizable: true,
				cpuOnly:      true,
				floating:     floating,
			}
			c.Equal(uint32(w32.WS_POPUP|w32.WS_CLIPSIBLINGS|w32.WS_CLIPCHILDREN), popup.w32WindowStyle(),
				"kind=%v floating=%v", one.kind, floating)
			c.Equal(one.exStyle, popup.w32WindowExStyle(), "kind=%v floating=%v", one.kind, floating)
		}
		plain := &Window{wnd: &apiWindow{}, kind: one.kind, undecorated: true, notResizable: true}
		c.Equal(uint32(w32.WS_CLIPSIBLINGS|w32.WS_CLIPCHILDREN|w32.WS_SYSMENU|w32.WS_MINIMIZEBOX|w32.WS_POPUP),
			plain.w32WindowStyle(), "kind=%v", one.kind)
		c.Equal(uint32(w32.WS_EX_APPWINDOW), plain.w32WindowExStyle(), "kind=%v", one.kind)
	}
}

// TestW32MouseActivate verifies that a click on a popup menu window is answered with MA_NOACTIVATE, so that it never
// takes the activation from its owner, while every other window leaves WM_MOUSEACTIVATE to DefWindowProc.
func TestW32MouseActivate(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}}
	result, handled := (&Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu}).w32MouseActivate()
	c.True(handled)
	c.Equal(uintptr(w32.MA_NOACTIVATE), result)
	result, handled = owner.w32MouseActivate()
	c.False(handled)
	c.Equal(uintptr(0), result)
	result, handled = (&Window{wnd: &apiWindow{}, kind: WindowKindMenu}).w32MouseActivate()
	c.False(handled, "a window of WindowKindMenu that is not a popup is activated as usual")
	c.Equal(uintptr(0), result)
}

// TestW32KeepHidden verifies that a tooltip window with no tooltip showing in it stays hidden when Windows would show
// it again as its owner is restored from a minimize, while every other show, and every other window, is left to
// DefWindowProc.
func TestW32KeepHidden(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}}
	tw := &Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindTooltip}
	tw.root = newRootPanel(tw)
	tw.root.setContent(nil)
	owner.tooltipWindow = tw
	c.True(tw.w32KeepHidden(w32.SW_PARENTOPENING), "no tooltip is showing, so the restore must not show the window")
	c.False(tw.w32KeepHidden(0), "a show the toolkit asks for itself is not refused")
	c.False(tw.w32KeepHidden(w32.SW_PARENTCLOSING))
	tw.root.setContent(NewPanel())
	c.False(tw.w32KeepHidden(w32.SW_PARENTOPENING), "a tooltip is showing, so the window may be shown")
	owner.tooltipWindow = nil
	c.True(tw.w32KeepHidden(w32.SW_PARENTOPENING), "a tooltip window its owner has let go of is never shown again")
	menu := &Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu}
	c.False(menu.w32KeepHidden(w32.SW_PARENTOPENING), "a menu window is left to DefWindowProc")
	c.False(owner.w32KeepHidden(w32.SW_PARENTOPENING))
	c.False((&Window{wnd: &apiWindow{}, kind: WindowKindTooltip}).w32KeepHidden(w32.SW_PARENTOPENING),
		"as is an application's own window of the tooltip kind")
}

// TestW32WindowClass verifies the class each window is created from: popup windows, a menu's and a tooltip's alike,
// get one of their own, with a drop shadow and no icon, while every other window, including an application's own of
// WindowKindMenu or WindowKindTooltip, gets the main class.
func TestW32WindowClass(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}}
	popup := &Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu}
	c.True(popup.w32Class() == &w32PopupWndClass)
	c.True((&Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindTooltip}).w32Class() == &w32PopupWndClass)
	c.True(owner.w32Class() == &w32MainWndClass)
	c.True((&Window{wnd: &apiWindow{}, kind: WindowKindMenu}).w32Class() == &w32MainWndClass)
	c.True((&Window{wnd: &apiWindow{}, kind: WindowKindTooltip}).w32Class() == &w32MainWndClass)
	c.Equal("UnisonPopup", w32PopupWndClass.name)
	c.Equal(wndProcClassName, w32MainWndClass.name)
	baseStyle := uint32(w32.CS_HREDRAW | w32.CS_VREDRAW | w32.CS_OWNDC)
	c.Equal(baseStyle|w32.CS_DROPSHADOW, w32PopupWndClass.style)
	c.Equal(baseStyle, w32MainWndClass.style)
	c.False(w32PopupWndClass.icon)
	c.True(w32MainWndClass.icon)
}

// TestW32NonClientMouseDownClosesMenus verifies that a press on a window's title bar or frame closes the window's open
// menus and hides its field suggestions, and that a window without a root panel tolerates one.
func TestW32NonClientMouseDownClosesMenus(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}}
	owner.root = newRootPanel(owner)
	mp := newTestMenuPanel(0, 0, 100, 100)
	newTestPopupWindow(owner, mp)
	owner.root.insertMenu(mp)
	host := &fakeSuggestionsHost{shown: true}
	owner.suggestions = host
	owner.w32NonClientMouseDown()
	c.Equal(0, len(owner.root.openMenuPanels))
	c.Nil(mp.menu.popupPanel)
	c.False(host.shown, "the suggestions are hidden")
	(&Window{wnd: &apiWindow{}}).w32NonClientMouseDown()
}

// TestW32PopupUnder verifies where a mouse message delivered to a window although the pointer is over a popup menu
// window goes: to the popup menu window of ours under the pointer, since a never-activated popup is neither the focus
// window a wheel is sent to nor the window holding the capture a press is sent to. One delivered to a popup menu window
// while the pointer is over the popup's owner goes to the owner, and every other one to the window it reached. A
// tooltip window, which takes no input, is never handed one.
func TestW32PopupUnder(t *testing.T) {
	c := check.New(t)
	priorWindows := windowList
	t.Cleanup(func() { windowList = priorWindows })
	owner := &Window{valid: true, wnd: &apiWindow{}}
	owner.wnd.wnd = 1
	popup := &Window{valid: true, wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu}
	popup.wnd.wnd = 2
	other := &Window{valid: true, wnd: &apiWindow{}}
	other.wnd.wnd = 3
	tooltip := &Window{valid: true, wnd: &apiWindow{}, owner: owner, kind: WindowKindTooltip}
	tooltip.wnd.wnd = 4
	windowList = []*Window{owner, popup, other, tooltip}
	underIs := func(hwnd windows.HWND) func(w32.POINT) windows.HWND {
		return func(w32.POINT) windows.HWND { return hwnd }
	}
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(2)) == popup, "handed on to the popup under the pointer")
	c.True(popup.w32PopupUnder(w32.POINT{}, underIs(2)) == popup, "a popup sent the message itself keeps it")
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(1)) == owner)
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(3)) == owner, "another top-level window of ours is not a popup")
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(9)) == owner, "nor is another program's window")
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(4)) == owner, "nor is a tooltip window, which takes no input")
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(0)) == owner)
	c.True(popup.w32PopupUnder(w32.POINT{}, underIs(1)) == owner, "a popup hands one over its owner to the owner")
	c.True(popup.w32PopupUnder(w32.POINT{}, underIs(3)) == popup, "but not one over another top-level window of ours")
	c.True(other.w32PopupUnder(w32.POINT{}, underIs(1)) == other, "nor does a window that is no popup")
	owner.valid = false
	c.True(popup.w32PopupUnder(w32.POINT{}, underIs(1)) == popup, "a disposed owner takes nothing")
	owner.valid = true
	popup.valid = false
	c.True(owner.w32PopupUnder(w32.POINT{}, underIs(2)) == owner, "a disposed popup takes nothing")
}

// TestW32CaptureTargetHandsPressesToThePopup verifies that a press delivered to the window holding the capture while
// the pointer is over a popup menu window of ours goes to that popup, or to the owner of a popup holding it while the
// pointer is over the owner, that the release of a button a popup records as down goes to the popup whichever window is
// under the pointer, and that every other message stays with the window it reached. The windows have no HWNDs, so the
// conversions between their client areas are left to Windows, which does nothing for them, and the position comes back
// unchanged.
func TestW32CaptureTargetHandsPressesToThePopup(t *testing.T) {
	c := check.New(t)
	priorWindows := windowList
	t.Cleanup(func() { windowList = priorWindows })
	owner := &Window{valid: true, wnd: &apiWindow{}, pressedButtons: map[int]bool{ButtonLeft: true}}
	owner.wnd.wnd = 1
	popup := &Window{valid: true, wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu, pressedButtons: map[int]bool{}}
	popup.wnd.wnd = 2
	windowList = []*Window{owner, popup}
	underIs := func(hwnd windows.HWND) func(w32.POINT) windows.HWND {
		return func(w32.POINT) windows.HWND { return hwnd }
	}
	pos := geom.NewPoint(10, 20)
	target, where := owner.w32CaptureTarget(true, ButtonRight, pos, underIs(2))
	c.True(target == popup, "a press over the popup is handed on to it")
	c.Equal(pos, where)
	target, where = owner.w32CaptureTarget(true, ButtonRight, pos, underIs(1))
	c.True(target == owner, "one over the owner stays with it")
	c.Equal(pos, where)
	target, _ = owner.w32CaptureTarget(false, ButtonRight, pos, underIs(1))
	c.True(target == owner, "the release of a button no popup records stays with the owner")
	popup.pressedButtons[ButtonRight] = true
	target, where = owner.w32CaptureTarget(false, ButtonRight, pos, underIs(1))
	c.True(target == popup, "the release of a button the popup records as down goes to the popup")
	c.Equal(pos, where)
	target, _ = owner.w32CaptureTarget(false, ButtonLeft, pos, underIs(2))
	c.True(target == owner, "the release of the owner's own button stays with it, even over the popup")
	target, where = popup.w32CaptureTarget(true, ButtonMiddle, pos, underIs(1))
	c.True(target == owner, "a press delivered to a popup holding the capture goes to the owner under the pointer")
	c.Equal(pos, where)
	popup.valid = false
	target, _ = owner.w32CaptureTarget(false, ButtonRight, pos, underIs(1))
	c.True(target == owner, "a disposed popup is sent nothing")
}

// TestW32PressOverTheOwnerGoesToTheOwner verifies that a press delivered to a popup menu window holding the capture
// while the pointer is over the popup's owner reaches the owner, as X11's owner-events grab reports it there: the owner
// takes the capture, so that the press's release reaches it once the menus have closed, the popup's own press ends,
// and the press closes every menu and reaches the owner's panel. A press handed to another popup leaves the capture
// where it is.
func TestW32PressOverTheOwnerGoesToTheOwner(t *testing.T) {
	c := check.New(t)
	priorWindows, priorWake := windowList, redrawWakePending
	owner := newMouseButtonTestWindow()
	t.Cleanup(func() {
		windowList = priorWindows
		redrawWakePending = priorWake
		delete(redrawSet, owner)
	})
	owner.valid = true
	owner.wnd.wnd = 1
	var ownerPresses []int
	owner.root.contentPanel.MouseDownCallback = func(_ geom.Point, button, _ int, _ mod.Modifiers) bool {
		ownerPresses = append(ownerPresses, button)
		return true
	}
	popup := newMouseButtonTestWindow()
	popup.owner = owner
	popup.kind = WindowKindMenu
	popup.focused = false
	popup.transient = true
	popup.wnd.wnd = 2
	mp := newTestMenuPanel(0, 0, 100, 100)
	mp.UpdateCursorCallback = func(_ geom.Point) *Cursor { return &Cursor{} }
	popup.root.setContent(mp)
	owner.root.insertMenu(mp)
	sub := &Window{valid: true, wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu}
	windowList = []*Window{owner, popup, sub}
	popup.wnd.mouseCaptured = true
	popup.mouseDown(geom.NewPoint(10, 10), ButtonLeft, 0)
	c.True(popup.inMouseDown)

	popup.w32HandOverCapture(sub)
	popup.w32HandOverCapture(popup)
	c.True(popup.wnd.mouseCaptured, "a press kept by the popup or handed to another leaves the capture with it")
	c.True(popup.inMouseDown)

	target, where := popup.w32CaptureTarget(true, ButtonRight, geom.NewPoint(150, 50),
		func(w32.POINT) windows.HWND { return 1 })
	c.True(target == owner)
	popup.w32HandOverCapture(target)
	c.False(popup.wnd.mouseCaptured)
	c.True(owner.wnd.mouseCaptured, "the owner takes the capture, so that the press's release reaches it")
	c.False(popup.inMouseDown, "the popup's own press is ended")
	target.mouseDown(where, ButtonRight, 0)
	c.Equal(0, len(owner.root.openMenuPanels), "the press closes every menu")
	c.Equal([]int{ButtonRight}, ownerPresses, "and reaches the owner's panel")
}

// TestW32CreationTitle verifies that a popup menu window is created without a title, since its menu's title is never
// shown, while every other window is created with its own, cut at any NUL, which CreateWindowExW refuses and so would
// otherwise cost the window its creation.
func TestW32CreationTitle(t *testing.T) {
	c := check.New(t)
	owner := &Window{wnd: &apiWindow{}, title: "owner"}
	c.Equal("owner", owner.w32CreationTitle())
	popup := &Window{wnd: &apiWindow{}, owner: owner, kind: WindowKindMenu, title: "File\x00"}
	c.Equal("", popup.w32CreationTitle())
	c.Equal("", (&Window{wnd: &apiWindow{}}).w32CreationTitle())
	c.Equal("Report", (&Window{wnd: &apiWindow{}, title: "Report\x00ing"}).w32CreationTitle())
	c.Equal("Report", w32WindowTitle("Report\x00"))
	c.Equal("", w32WindowTitle("\x00Report"))
	c.Equal("Report", w32WindowTitle("Report"))
}

// TestW32PopupContentScale verifies the scale a popup menu window's content rect is sized with: that of the display
// holding the rect's origin, so that a menu fitted to a secondary display at another scale than the primary's, where
// the popup was created, gets the pixel size it was fitted for, or the window's own scale when no display holds it.
func TestW32PopupContentScale(t *testing.T) {
	c := check.New(t)
	primary := &Display{Frame: geom.NewRect(0, 0, 3840, 2160), Scale: geom.NewPoint(2, 2), Primary: true}
	secondary := &Display{Frame: geom.NewRect(3840, 0, 1920, 1080), Scale: geom.NewPoint(1, 1)}
	displays := []*Display{primary, secondary}
	own := geom.NewPoint(2, 2)
	c.Equal(geom.NewPoint(1, 1), w32PopupContentScale(geom.NewPoint(4000, 100), displays, own))
	c.Equal(geom.NewPoint(2, 2), w32PopupContentScale(geom.NewPoint(100, 100), displays, own))
	c.Equal(geom.NewPoint(1, 1), w32PopupContentScale(geom.NewPoint(3840, 0), displays, own),
		"the shared edge belongs to the display starting there")
	c.Equal(own, w32PopupContentScale(geom.NewPoint(-50, -50), displays, own),
		"a point on no display keeps the own scale")
	c.Equal(own, w32PopupContentScale(geom.NewPoint(100, 100), nil, own))
}

// TestW32LeaveUnreported verifies that a window giving up or losing the capture has a pointer exit to report only when
// a WM_MOUSELEAVE was consumed during the capture, which leaves tracking off, and not when the pointer never left, when
// the capture is held again, or when the window is gone.
func TestW32LeaveUnreported(t *testing.T) {
	c := check.New(t)
	w := &Window{wnd: &apiWindow{}, valid: true}
	c.True(w.w32LeaveUnreported(), "tracking is off after a leave consumed during the capture")
	w.wnd.mouseTracked = true
	c.False(w.w32LeaveUnreported(), "tracking still armed, so the pointer never left")
	w.wnd.mouseTracked = false
	w.wnd.mouseCaptured = true
	c.False(w.w32LeaveUnreported(), "the capture held again")
	w.wnd.mouseCaptured = false
	w.valid = false
	c.False(w.w32LeaveUnreported(), "a window the release disposed of")
}

// TestW32CaptureLostReportsTheConsumedLeave verifies that a window losing the capture with the cursor outside its
// client area, and the WM_MOUSELEAVE of the press that took the pointer out consumed during the capture, reports the
// leave then, forgetting the tooltip the press took down so that coming back to the panel shows it again, while one
// with the cursor inside, or with tracking still armed, leaves that to the mouse messages that follow.
func TestW32CaptureLostReportsTheConsumedLeave(t *testing.T) {
	c := check.New(t)
	priorWindows := windowList
	t.Cleanup(func() { windowList = priorWindows })
	w := newMouseButtonTestWindow()
	w.valid = true
	windowList = []*Window{w}
	content := w.root.contentPanel
	content.MouseDownCallback = func(geom.Point, int, int, mod.Modifiers) bool { return true }
	content.Tooltip = NewPanel()
	pt := geom.NewPoint(10, 10)
	for _, one := range []struct {
		name      string
		tracked   bool
		inside    bool
		forgotten bool
	}{
		{name: "leave consumed, cursor outside", forgotten: true},
		{name: "leave consumed, cursor inside", inside: true},
		{name: "tracking still armed", tracked: true},
	} {
		w.lastTooltip = content.Tooltip // As hovering the panel before the press left it.
		w.mouseDown(pt, ButtonLeft, 0)
		w.wnd.mouseCaptured = true
		w.wnd.mouseTracked = one.tracked
		w.w32CaptureLost(one.inside)
		c.False(w.wnd.mouseCaptured, one.name)
		c.False(w.inMouseDown, one.name)
		c.Equal(one.forgotten, w.lastTooltip == nil, one.name)
	}
}

// TestW32DestroyGivesUpTheCapture verifies that destroying a window releases the mouse capture it holds, so that the
// capture change destroying it would otherwise report is not answered with releases to a window already disposed of.
func TestW32DestroyGivesUpTheCapture(t *testing.T) {
	c := check.New(t)
	w := &Window{wnd: &apiWindow{}, glCtx: &apiGLContext{}}
	w.wnd.mouseCaptured = true
	w.nativeDestroy()
	c.False(w.wnd.mouseCaptured)
}

// TestW32CaptureLostReleasesHandedOnPresses verifies that a window losing the capture ends not only its own presses but
// the one it handed on to a popup menu window (see w32CaptureTarget), whose release would have come through the window
// that lost the capture and so will never arrive.
func TestW32CaptureLostReleasesHandedOnPresses(t *testing.T) {
	c := check.New(t)
	priorWindows := windowList
	t.Cleanup(func() { windowList = priorWindows })
	owner := newMouseButtonTestWindow()
	owner.valid = true
	owner.wnd.mouseCaptured = true
	popup := newMouseButtonTestWindow()
	popup.valid = true
	popup.owner = owner
	popup.kind = WindowKindMenu
	other := newMouseButtonTestWindow()
	other.valid = true
	windowList = []*Window{owner, popup, other}
	pt := geom.NewPoint(10, 10)
	owner.mouseDown(pt, ButtonLeft, 0)
	popup.mouseDown(pt, ButtonRight, 0)
	other.mouseDown(pt, ButtonLeft, 0)
	owner.w32CaptureLost(true)
	c.False(owner.wnd.mouseCaptured)
	c.False(owner.inMouseDown, "the window's own press is ended")
	c.False(popup.inMouseDown, "and so is the one handed on to the popup")
	c.Equal(0, len(popup.pressedButtons))
	c.True(other.inMouseDown, "another top-level window's press is left alone")
}

// TestW32CaptureLostReleasesOutsideEveryPanel verifies that the releases a window losing the capture synthesizes, for
// its own press and for one handed on to a popup menu window, are delivered outside every panel, as those of
// endPressesForContextMenu are, so that a panel holding a press under the pointer does not take the release for a
// click, as a Button would when a native dialog opening from a timer takes the capture.
func TestW32CaptureLostReleasesOutsideEveryPanel(t *testing.T) {
	c := check.New(t)
	priorWindows := windowList
	t.Cleanup(func() { windowList = priorWindows })
	owner := newMouseButtonTestWindow()
	owner.wnd.mouseCaptured = true
	popup := newMouseButtonTestWindow()
	popup.valid = true
	popup.owner = owner
	popup.kind = WindowKindMenu
	windowList = []*Window{owner, popup}
	var releases []geom.Point
	for _, w := range []*Window{owner, popup} {
		content := w.root.contentPanel
		content.MouseDownCallback = func(geom.Point, int, int, mod.Modifiers) bool { return true }
		content.MouseUpCallback = func(where geom.Point, _ int, _ mod.Modifiers) bool {
			releases = append(releases, where)
			return true
		}
	}
	pt := geom.NewPoint(10, 10)
	owner.mouseDown(pt, ButtonLeft, 0)
	popup.mouseDown(pt, ButtonRight, 0)
	owner.w32CaptureLost(true)
	c.Equal([]geom.Point{
		owner.root.contentPanel.PointFromRoot(offPanelPoint),
		popup.root.contentPanel.PointFromRoot(offPanelPoint),
	}, releases)
}

// TestW32InClientArea verifies that the right and bottom edges of a client area are exclusive: ClientToScreen of the
// client rect's right and bottom gives the first pixel outside the area, where a decorated window's resize border
// begins, and a pointer there counted as inside would have the window set its own cursor over the resize cursor.
func TestW32InClientArea(t *testing.T) {
	c := check.New(t)
	topLeft := w32.POINT{X: 100, Y: 50}
	bottomRight := w32.POINT{X: 300, Y: 150}
	c.True(w32InClientArea(topLeft, topLeft, bottomRight))
	c.True(w32InClientArea(w32.POINT{X: 299, Y: 149}, topLeft, bottomRight))
	c.False(w32InClientArea(w32.POINT{X: 300, Y: 100}, topLeft, bottomRight), "the first pixel right of the area")
	c.False(w32InClientArea(w32.POINT{X: 200, Y: 150}, topLeft, bottomRight), "the first pixel below it")
	c.False(w32InClientArea(w32.POINT{X: 99, Y: 100}, topLeft, bottomRight))
	c.False(w32InClientArea(w32.POINT{X: 200, Y: 49}, topLeft, bottomRight))
}

// TestModalCenterFrameInDisplaySpace verifies that a window is centered over another in the display's raw pixels
// rather than in the window-rect space, which keeps a raw-pixel origin with a logical size: at 150%, a 400x300 dialog
// over an 800x600 window at the origin lands 300 pixels in and 150 down, not 200 and 100.
func TestModalCenterFrameInDisplaySpace(t *testing.T) {
	c := check.New(t)
	d := &Display{
		Frame: geom.NewRect(0, 0, 2880, 1620), Usable: geom.NewRect(0, 0, 2880, 1620),
		Scale: geom.NewPoint(1.5, 1.5),
	}
	c.Equal(geom.NewRect(300, 150, 400, 300),
		modalCenterFrame(d, geom.NewRect(0, 0, 800, 600), geom.NewRect(0, 0, 400, 300)))
}

// w32StaleSurfaceProps are surface props no display's text settings resolve to.
var w32StaleSurfaceProps = canvassurface.Props{PixelGeometry: PixelGeometryBGRV}

// newW32TextSettingsTestWindows makes the given number of windows the only ones there are, each with a handle no window
// has and with surface props that have been resolved, for its display's layout whatever TextPixelGeometryEnvKey says.
func newW32TextSettingsTestWindows(t *testing.T, count int) []*Window {
	t.Helper()
	t.Setenv(TextPixelGeometryEnvKey, "")
	priorWindows, priorRedrawSet, priorWakePending := windowList, redrawSet, redrawWakePending
	t.Cleanup(func() { windowList, redrawSet, redrawWakePending = priorWindows, priorRedrawSet, priorWakePending })
	redrawSet = make(map[*Window]struct{})
	windowList = make([]*Window, 0, count)
	for i := range count {
		w := newMouseButtonTestWindow()
		w.valid = true
		w.wnd.wnd = ^windows.HWND(i + 1)
		w.surfaceProps()
		windowList = append(windowList, w)
	}
	return windowList
}

// TestW32TextMonitorCheck verifies that a window that was last drawn for another display redraws with the text settings
// of the one it is on when it is moved, and also when it is resized, which can take it onto another display without
// moving its origin.
func TestW32TextMonitorCheck(t *testing.T) {
	c := check.New(t)
	for _, msg := range []uint32{w32.WM_MOVE, w32.WM_SIZE} {
		w := newW32TextSettingsTestWindows(t, 1)[0]
		current := w.surfaceProps()
		w.wnd.textMonitor = w32.MonitorFromWindow(w.wnd.wnd, w32.MONITOR_DEFAULTTONEAREST)
		w32WndProc(w.wnd.wnd, msg, 0, 0)
		c.Equal(0, len(redrawSet), "%#x: still on the same display", msg)

		w.lastSurfaceProps = w32StaleSurfaceProps
		w.wnd.textMonitor = ^w32.HMONITOR(0)
		w32WndProc(w.wnd.wnd, msg, 0, 0)
		c.Equal(1, len(redrawSet), "%#x: now on another", msg)
		c.Equal(current, w.surfaceProps(), "%#x", msg)
	}
}

// TestW32SettingChangeRedraws verifies that a broadcast that something about the system has changed redraws only the
// windows whose text settings are no longer those they were last drawn with, however many windows receive it.
func TestW32SettingChangeRedraws(t *testing.T) {
	c := check.New(t)
	for _, msg := range []uint32{w32.WM_SETTINGCHANGE, w32.WM_DISPLAYCHANGE} {
		wnds := newW32TextSettingsTestWindows(t, 3)
		current := wnds[1].surfaceProps()
		generation := textSettingsGeneration.Load()
		broadcast := func() {
			for _, w := range wnds {
				w32WndProc(w.wnd.wnd, msg, 0, 0)
			}
		}
		broadcast()
		c.Equal(0, len(redrawSet), "%#x: nothing about text has changed", msg)

		wnds[1].lastSurfaceProps = w32StaleSurfaceProps
		broadcast()
		c.Equal(map[*Window]struct{}{wnds[1]: {}}, redrawSet, "%#x: changed for one window", msg)
		c.Equal(current, wnds[1].surfaceProps(), "%#x", msg)
		c.Equal(generation, textSettingsGeneration.Load(), "%#x: no window has the others start over", msg)

		undrawn := wnds[2]
		undrawn.surfacePropsGen = 0
		undrawn.lastSurfaceProps = w32StaleSurfaceProps
		broadcast()
		c.Equal(1, len(redrawSet), "%#x: a window yet to be drawn is left alone", msg)
	}
}
