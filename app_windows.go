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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xio"
	"github.com/richardwilkes/unison/enums/thememode"
	"github.com/richardwilkes/unison/internal/w32"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var w32AppUsesLightThemeValue = uint32(1)

// w32MainThreadID holds the thread ID of the main (UI) thread, captured during startup so that nativePostEmptyEvent can
// wake the main event loop from any goroutine without touching UI-thread-only state such as windowList.
var w32MainThreadID atomic.Uint32

func w32IsWindows10BuildOrGreater(build uint32) bool {
	cond := w32.VerSetConditionMask(0, w32.VER_MAJORVERSION, w32.VER_GREATER_EQUAL)
	cond = w32.VerSetConditionMask(cond, w32.VER_MINORVERSION, w32.VER_GREATER_EQUAL)
	cond = w32.VerSetConditionMask(cond, w32.VER_BUILDNUMBER, w32.VER_GREATER_EQUAL)
	return w32.RtlVerifyVersionInfo(&w32.OSVERSIONINFOEXW{
		MajorVersion: 10,
		MinorVersion: 0,
		BuildNumber:  build,
	}, w32.VER_MAJORVERSION|w32.VER_MINORVERSION|w32.VER_BUILDNUMBER, cond) == 0
}

func nativeBeginStartup() error {
	w32MainThreadID.Store(windows.GetCurrentThreadId())
	nativeFillKeyCodes()
	if w32IsWindows10BuildOrGreater(w32.Windows10CreatorsUpdateBuild) {
		w32.SetProcessDpiAwarenessContext(w32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	} else {
		w32.SetProcessDpiAwareness(w32.PROCESS_PER_MONITOR_DPI_AWARE)
	}
	return w32.OleInitialize()
}

func nativeLateInit() {
	keyPath := `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	k, err := registry.OpenKey(registry.CURRENT_USER, keyPath, syscall.KEY_NOTIFY|registry.QUERY_VALUE)
	if err != nil {
		errs.Log(errs.NewWithCause("unable to open dark mode key", err), "key", "CURRENT_USER", "path", keyPath)
		return
	}
	if err = w32UpdateTheme(k, true); err != nil {
		errs.Log(err)
		xio.CloseIgnoringErrors(k)
		return
	}
	go w32MonitorThemeChanges(k)
}

func w32MonitorThemeChanges(key registry.Key) {
	defer xio.CloseIgnoringErrors(key)
	for {
		if err := windows.RegNotifyChangeKeyValue(windows.Handle(key), false, windows.REG_NOTIFY_CHANGE_NAME|windows.REG_NOTIFY_CHANGE_LAST_SET, 0, false); err != nil {
			errs.Log(err)
			return
		}
		if err := w32UpdateTheme(key, false); err != nil {
			errs.Log(err)
			return
		}
	}
}

// nativeFilesRequestedAtLaunch returns nil, since files requested at launch arrive on the command line here.
func nativeFilesRequestedAtLaunch() []string {
	return nil
}

func nativeFinalFinishStartup() {
	// Not used on Windows
}

func nativeTerminate() error {
	// Not used on Windows
	return nil
}

func nativeBeep() {
	w32.MessageBeep(w32.MB_OK)
}

func nativeIsColorModeTrackingPossible() bool {
	return true
}

func nativeIsDarkModeEnabled() bool {
	return atomic.LoadUint32(&w32AppUsesLightThemeValue) == 0
}

// nativeDefaultTextGamma is the correction that matches what DirectWrite draws with the ClearType settings of the
// primary display. A window takes those of the display it is on instead (Window.nativeTextSettings).
func nativeDefaultTextGamma() (gamma, contrast float32) {
	settings := w32DisplayTextSettings(w32PrimaryDisplayName(), w32.PrimaryDisplayOrientation())
	return settings.gamma, settings.contrast
}

// nativeTextPixelGeometry reports what ClearType is set up for on the primary display, which is the layout the
// ClearType tuner settled on for that panel and the one every other application there is drawing text for. A window
// takes the layout of the display it is on instead (Window.nativeTextSettings).
func nativeTextPixelGeometry() (geometry PixelGeometry, final bool) {
	return w32DisplayTextSettings(w32PrimaryDisplayName(), w32.PrimaryDisplayOrientation()).geometry, true
}

// w32TextPixelGeometry maps the system's font smoothing settings, the rotation of a display and what the ClearType
// tuner recorded for it to the subpixel layout text should be rendered for there. The tuner's record is the more
// specific and wins where it says anything: it is per display, where the system-wide orientation is one answer for
// all of them, and it can say that a display has no usable layout at all.
func w32TextPixelGeometry(smoothing bool, smoothingType, orientation, rotation uint32, tuned w32ClearType) PixelGeometry {
	if !smoothing || smoothingType != w32.FE_FONTSMOOTHINGCLEARTYPE || tuned.level == 0 || tuned.pixelStructure == 0 {
		return PixelGeometryUnknown
	}
	bgr := orientation == w32.FE_FONTSMOOTHINGORIENTATIONBGR
	switch rotation {
	case w32.DMDO_DEFAULT:
	case w32.DMDO_180:
		// The setting describes the panel the right way up; upside down, its stripes run in the opposite order.
		bgr = !bgr
	default:
		// In portrait the stripes are stacked vertically. GDI's ClearType carries on as though they were not, and
		// which of the two vertical orders a quarter turn produces depends on which way the driver counts it, so
		// rather than risk colored fringes, fall back to grayscale.
		return PixelGeometryUnknown
	}
	if tuned.pixelStructure > 0 {
		// The tuner recorded what the user picked on the display as it is mounted, so it is not reversed. Neither is
		// the primary display's record when it stands in for one this display lacks: that may be wrong for a display
		// mounted the other way up, but it is what DirectWrite does, and so what other applications draw there.
		bgr = tuned.pixelStructure == 2
	}
	if bgr {
		return PixelGeometryBGRH
	}
	return PixelGeometryRGBH
}

// nativeTextFitting is how DirectWrite fits ClearType text: it runs the font's TrueType instructions as its ClearType
// interpreter does, following the font's gasp table and leaving the horizontal moves of fonts written for ClearType
// unrounded, and its text layouts space the glyphs as designed.
func nativeTextFitting() *textFitting {
	return &textFitting{hinting: font.HintingFull, style: font.HintingStyleClearType}
}

func nativeDoubleClickInterval() time.Duration {
	return w32.GetDoubleClickTime()
}

func w32UpdateTheme(k registry.Key, sync bool) error {
	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return errs.NewWithCause("unable to retrieve current dark mode value", err)
	}
	var swapped bool
	if val == 0 {
		swapped = atomic.CompareAndSwapUint32(&w32AppUsesLightThemeValue, 1, 0)
	} else {
		swapped = atomic.CompareAndSwapUint32(&w32AppUsesLightThemeValue, 0, 1)
	}
	if swapped && CurrentThemeMode() == thememode.Auto {
		if sync {
			ThemeChanged()
		} else {
			InvokeTask(ThemeChanged)
		}
	}
	return nil
}

func nativePollEvents() {
	var msg w32.MSG
	for w32.PeekMessageW(&msg, 0, 0, 0, w32.PM_REMOVE) {
		if msg.Message == w32.WM_QUIT {
			closeAllWindows()
		} else {
			w32.TranslateMessage(&msg)
			w32.DispatchMessageW(&msg)
		}
	}

	// Hack to release some modifiers keys that the system did not emit KEYUP events for.
	if hwnd := w32.GetActiveWindow(); hwnd != 0 {
		if window := w32FindWindowByHWND(hwnd); window != nil {
			for _, key := range w32CollectStuckModifiers(window.pressedKeys, w32.GetKeyState) {
				window.keyReleased(key, window.CurrentKeyModifiers())
			}
		}
	}
}

// w32StuckModifierKeys maps each modifier key that Windows sometimes fails to deliver a KEYUP for to the virtual-key
// code used to query its current state. These must be virtual-key codes (VK_*), since that is what GetKeyState takes,
// not the raw scan codes used by rawScanCodeToKeyCodeMap to translate WM_KEYDOWN/WM_KEYUP events.
var w32StuckModifierKeys = []struct {
	virtualKey int
	key        KeyCode
}{
	{w32.VK_LSHIFT, KeyLShift},
	{w32.VK_RSHIFT, KeyRShift},
	{w32.VK_LWIN, KeyLCommand},
	{w32.VK_RWIN, KeyRCommand},
}

// w32CollectStuckModifiers returns the modifier keys that pressedKeys still considers held even though getKeyState
// reports them as up, meaning the KEYUP event was never delivered and a release needs to be synthesized.
func w32CollectStuckModifiers(pressedKeys map[KeyCode]bool, getKeyState func(virtualKey int) uint16) []KeyCode {
	var stuck []KeyCode
	for _, k := range w32StuckModifierKeys {
		if pressedKeys[k.key] && getKeyState(k.virtualKey)&0x8000 == 0 {
			stuck = append(stuck, k.key)
		}
	}
	return stuck
}

func nativeWaitEvents() {
	w32.WaitMessage()
	nativePollEvents()
}

func nativePostEmptyEvent() {
	if platformInited.Load() {
		// Post directly to the main thread's message queue rather than to a window. nativePostEmptyEvent may be called
		// from arbitrary goroutines, so it must not touch windowList, which is UI-thread-only state, and posting to a
		// window would not work anyway when no windows exist: PostMessageW with a null hwnd posts to the *calling*
		// thread's queue, which would fail to wake the main loop blocked in WaitMessage.
		w32.PostThreadMessageW(w32MainThreadID.Load(), w32.WM_NULL, 0, 0)
	}
}

// nativeWithAutoreleasePool runs f directly: autorelease pools are a macOS concept with no Win32 counterpart.
func nativeWithAutoreleasePool(f func()) {
	f()
}
