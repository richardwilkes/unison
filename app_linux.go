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
	"time"

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xos"
	"github.com/richardwilkes/toolbox/v3/xreflect"
	"github.com/richardwilkes/unison/enums/thememode"
	"github.com/richardwilkes/unison/internal/x11"
)

var (
	// x11Conn is UI-thread-only state; everything that touches it must run on the UI thread. The one exception is
	// waking the event loop from another goroutine, which goes through x11PostConn below instead.
	x11Conn *x11.Conn
	// x11PostConn mirrors x11Conn for use by nativePostEmptyEvent, which may be called from any goroutine and therefore
	// cannot read x11Conn without racing nativeTerminate's teardown of it on the UI thread.
	x11PostConn             atomic.Pointer[x11.Conn]
	linuxColorModeTrackable atomic.Bool
	linuxDarkModeEnabled    atomic.Bool
	linuxPortalHasValue     atomic.Bool
	linuxPortalValue        atomic.Uint32 // 0 = no preference, 1 = prefer dark, 2 = prefer light
	// linuxTextPixelGeometry is the subpixel layout the desktop asked for, offset by one so that the zero value means
	// the desktop has not been asked yet.
	linuxTextPixelGeometry atomic.Int32
)

func nativeBeginStartup() error {
	var err error
	if x11Conn, err = x11.NewConn(); err != nil {
		return err
	}
	x11PostConn.Store(x11Conn)
	nativeFillKeyCodes()
	return nil
}

func nativeLateInit() {
	// Dark mode is detected from two sources, in priority order:
	//   1. The XDG Desktop Portal "color-scheme" appearance setting (GNOME 42+, KDE Plasma 5.23+).
	//   2. XSETTINGS, the GTK theme published over X11 (Cinnamon, MATE, XFCE, Budgie, GNOME on X11, ...).
	// The portal is the modern cross-desktop standard; XSETTINGS covers desktops that do not implement it.
	x11Conn.InitXSettings()
	linuxRecomputeTextPixelGeometry()
	currentTextFitting.Store(defaultTextFitting())
	if value, ok := x11.ReadColorScheme(); ok {
		linuxPortalValue.Store(value)
		linuxPortalHasValue.Store(true)
	}
	linuxRecomputeDarkMode()
	// The dynamic colors have already been built assuming light mode (RebuildDynamicColors runs before nativeLateInit),
	// so if we detected dark mode at launch, trigger a rebuild now, before the first frame is shown.
	if linuxDarkModeEnabled.Load() && CurrentThemeMode() == thememode.Auto {
		ThemeChanged()
	}
	x11.WatchColorScheme(func(value uint32) {
		InvokeTask(func() {
			linuxPortalValue.Store(value)
			linuxPortalHasValue.Store(true)
			if linuxRecomputeDarkMode() {
				ThemeChanged()
			}
		})
	})
	// Last, so that it rides on the session bus connection the color-scheme support above has already established. See
	// accessibility_linux.go for what it costs an application nothing is watching.
	linuxA11yStatusInit()
}

// linuxRecomputeDarkMode recombines the portal and XSETTINGS sources into the cached dark-mode state, returning whether
// either the tracking-possible or dark-mode value changed. It must be called on the main thread.
func linuxRecomputeDarkMode() bool {
	var dark, trackable bool
	if linuxPortalHasValue.Load() {
		switch linuxPortalValue.Load() {
		case 1: // prefer dark
			dark = true
			trackable = true
		case 2: // prefer light
			dark = false
			trackable = true
		}
	}
	if !trackable { // The portal gave no definite answer; fall back to the GTK theme via XSETTINGS.
		if d, ok := x11Conn.XSettingsDark(); ok {
			dark = d
			trackable = true
		}
	}
	trackableChanged := linuxColorModeTrackable.Swap(trackable) != trackable
	darkChanged := linuxDarkModeEnabled.Swap(dark) != dark
	return trackableChanged || darkChanged
}

// linuxXSettingsChanged is invoked from the X11 event loop when the XSETTINGS manager's property changes.
func linuxXSettingsChanged() {
	themeChanged := x11Conn.RefreshXSettings() && linuxRecomputeDarkMode()
	linuxRefreshTextSettings()
	if themeChanged {
		ThemeChanged()
	}
}

// linuxRefreshTextSettings reads again what the desktop asks of text, and has every window redraw if it has changed.
func linuxRefreshTextSettings() {
	geometryChanged := linuxRecomputeTextPixelGeometry()
	if linuxUpdateTextFitting(defaultTextFitting()) || geometryChanged {
		textSettingsChanged()
	}
}

// linuxUpdateTextFitting has glyphs fitted as the desktop now asks for and reports whether that is a change. One that
// also spaces them differently is left for the next start: text keeps the widths it was laid out with, which the glyphs
// would no longer match.
func linuxUpdateTextFitting(fitting *textFitting) bool {
	current := currentTextFitting.Load()
	if *fitting == *current || fitting.wholePixels != current.wholePixels {
		return false
	}
	currentTextFitting.Store(fitting)
	return true
}

// linuxRecomputeTextPixelGeometry reads the subpixel layout the desktop asks text to be drawn for again and reports
// whether it has changed.
func linuxRecomputeTextPixelGeometry() bool {
	geometry := int32(linuxPixelGeometryFromRGBA(x11Conn.XSettingsRGBA(), x11Conn.XResourceRGBA())) + 1
	return linuxTextPixelGeometry.Swap(geometry) != geometry
}

// nativeFilesRequestedAtLaunch returns nil, since files requested at launch arrive on the command line here.
func nativeFilesRequestedAtLaunch() []string {
	return nil
}

func nativeFinalFinishStartup() {
}

func nativeTerminate() error {
	// First, so the registry is told the application is going before the rest of the platform is taken apart. It needs
	// nothing from the X11 connection: the last resort for finding the accessibility bus reads the root window's
	// AT_SPI_BUS property when a join begins, on the UI thread, rather than while leaving.
	linuxA11yTerminate()
	if x11Conn != nil {
		// Withdraw the connection from nativePostEmptyEvent before closing it. A goroutine that loaded the pointer just
		// before the swap may still call PostEmptyEvent concurrently with (or after) Close, which is safe: it becomes
		// a no-op once the connection's event channel shuts down.
		x11PostConn.Store(nil)
		x11Conn.Close()
		x11Conn = nil
	}
	return nil
}

func nativeBeep() {
	if x11Conn == nil {
		// There is no connection to an X server until Start has run (or once Terminate has finished), which is the
		// permanent state of a headless process such as a test run on a machine without a display, so there is no
		// bell to ring. A beep is only ever a hint, so there is nothing to make up for.
		return
	}
	x11Conn.Bell(0)
}

func nativeIsColorModeTrackingPossible() bool {
	return linuxColorModeTrackable.Load()
}

func nativeIsDarkModeEnabled() bool {
	return linuxDarkModeEnabled.Load()
}

// nativeTextPixelGeometry reports the subpixel layout the desktop has configured for text. That is not known until
// nativeLateInit has asked, which takes the connection to the X server; before then the answer is that there is none,
// and is not final.
func nativeTextPixelGeometry() (geometry PixelGeometry, final bool) {
	if v := linuxTextPixelGeometry.Load(); v != 0 {
		return PixelGeometry(v - 1), true
	}
	return PixelGeometryUnknown, false
}

// nativeDefaultTextGamma is no correction at all -- a gamma of 1 and no contrast -- which is what the rest of a Linux
// desktop draws: FreeType hands its clients plain coverage and leaves gamma to them, and neither Qt nor GTK applies any
// to ordinary text.
func nativeDefaultTextGamma() (gamma, contrast float32) {
	return 1, 0
}

// linuxPixelGeometryFromRGBA maps the desktop's subpixel layout settings to a PixelGeometry. Each is one of "rgb",
// "bgr", "vrgb", "vbgr" and "none", or fontconfig's number for it, 1 to 5 in that order, or empty when not set.
// XSETTINGS is what GTK-based desktops publish and keep up to date, so it wins over the X resource, which KDE writes
// and which is otherwise whatever ~/.Xresources was loaded with at login. With neither there is no layout to render for
// and text stays grayscale, as it does in Qt and GTK applications on a desktop that has configured nothing: guessing
// RGB would fringe on every panel that is not.
func linuxPixelGeometryFromRGBA(xsettings, xresource string) PixelGeometry {
	for _, rgba := range []string{xsettings, xresource} {
		switch rgba {
		case "rgb", "1":
			return PixelGeometryRGBH
		case "bgr", "2":
			return PixelGeometryBGRH
		case "vrgb", "3":
			return PixelGeometryRGBV
		case "vbgr", "4":
			return PixelGeometryBGRV
		case "none", "5":
			return PixelGeometryUnknown
		}
	}
	return PixelGeometryUnknown
}

// nativeTextFitting is what the desktop has configured for text. That takes the connection to the X server, so before
// Start it is what a desktop that has configured nothing gets.
func nativeTextFitting() *textFitting {
	if x11Conn == nil {
		return linuxTextFitting("", "", 1)
	}
	scale, err := x11Conn.ContentScale()
	if err != nil {
		scale = 1
	}
	return linuxTextFitting(x11Conn.XSettingsHintStyle(), x11Conn.XResourceHintStyle(), scale)
}

// linuxTextFitting maps the desktop's hint style settings, each a fontconfig name or number or empty when not set, to
// how Qt fits text for them, with XSETTINGS winning over the X resource as it does for the subpixel layout. Medium and
// full hinting space glyphs by whole pixels, but not on a scaled display, as text is laid out before it is scaled and
// the pixels would not be the screen's. Slight hinting, the default, spaces them as designed. FreeType does that one
// with its auto-hinter, which there is none of here, so the font's instructions stand in for it: as FreeType runs them,
// they too move the outlines little but vertically.
func linuxTextFitting(xsettings, xresource string, scale float32) *textFitting {
	fitting := &textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}
	for _, hintStyle := range []string{xsettings, xresource} {
		switch hintStyle {
		case "hintnone", "0":
			return unhintedText()
		case "hintslight", "1":
			return fitting
		case "hintmedium", "2", "hintfull", "3":
			fitting.wholePixels = scale == 1
			return fitting
		}
	}
	return fitting
}

func nativeDoubleClickInterval() time.Duration {
	return 500 * time.Millisecond
}

func nativeWaitEvents() {
	// Block until at least one event is available so the event loop idles instead of spinning. Then process that event
	// along with any others that are already pending. They are handled one at a time rather than pulling them all at
	// once, so that a nested event loop started by a handler (such as the one used for the source side of drag & drop)
	// is able to see the events that are still pending.
	x11ProcessEvent(x11Conn.WaitEvents(nil))
	if x11Conn.Dead() {
		// The connection to the X server was lost (server exit, dropped remote session, etc.). No further events can
		// ever arrive and every request now fails immediately, so returning would leave the main loop spinning at full
		// speed on a dead connection. Do what Xlib's fatal IO error handler does and exit, but through xos.Exit so the
		// registered exit hooks (including the normal quit path) still get a chance to clean up. An orderly quit never
		// reaches this point, since it tears the connection down from within xos.Exit and the process terminates
		// before the main loop runs again.
		errs.Log(errs.New("connection to X server lost"))
		xos.Exit(1)
	}
	for {
		e := x11Conn.PollEvents(nil)
		if xreflect.IsNil(e) {
			return
		}
		x11ProcessEvent(e)
	}
}

func nativePostEmptyEvent() {
	// This runs on arbitrary goroutines, so it must use the atomic x11PostConn handle rather than x11Conn, whose
	// non-atomic teardown in nativeTerminate would race the check here.
	if conn := x11PostConn.Load(); conn != nil {
		conn.PostEmptyEvent()
	}
}

// nativeWithAutoreleasePool runs f directly: autorelease pools are a macOS concept with no X11 counterpart.
func nativeWithAutoreleasePool(f func()) {
	f()
}
