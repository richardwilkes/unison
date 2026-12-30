// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package unison

import (
	"os"
	"sync"
	"testing"

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/unison/internal/x11"
)

// TestPostEmptyEventRacesTerminate is the regression test for the shutdown race between nativeTerminate and
// nativePostEmptyEvent. Before the fix, nativePostEmptyEvent nil-checked and dereferenced x11Conn — UI-thread-only
// state that nativeTerminate tears down — from arbitrary goroutines with no synchronization, a data race flagged
// by -race during quit. The wake path now goes through the atomic x11PostConn handle, which nativeTerminate withdraws
// before closing the connection. This test hammers nativePostEmptyEvent from several goroutines while the main
// goroutine repeatedly publishes and withdraws a connection the way startup and terminate do; under -race it fails if
// any access is unsynchronized. A zero-value x11.Conn works here because PostEmptyEvent on an unconnected Conn is a
// documented no-op (see x11's TestPostEmptyEventSafeOnUnconnectedConn). This test mutates global state and therefore
// must not call t.Parallel.
func TestPostEmptyEventRacesTerminate(_ *testing.T) {
	saved := x11PostConn.Load()
	defer x11PostConn.Store(saved)
	conn := &x11.Conn{}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					nativePostEmptyEvent()
				}
			}
		}()
	}
	for range 1000 {
		x11PostConn.Store(conn) // What nativeBeginStartup does after connecting.
		x11PostConn.Store(nil)  // What nativeTerminate does before closing the connection.
	}
	close(stop)
	wg.Wait()
}

// TestLinuxPixelGeometryFromRGBA verifies the mapping of the desktop's subpixel layout settings: XSETTINGS wins over
// the X resource, "none" from either turns subpixel text off, and so does neither of them saying anything.
func TestLinuxPixelGeometryFromRGBA(t *testing.T) {
	for _, one := range []struct {
		xsettings string
		xresource string
		expected  PixelGeometry
	}{
		{"", "", PixelGeometryUnknown},
		{"rgb", "", PixelGeometryRGBH},
		{"bgr", "", PixelGeometryBGRH},
		{"vrgb", "", PixelGeometryRGBV},
		{"vbgr", "", PixelGeometryBGRV},
		{"none", "", PixelGeometryUnknown},
		{"", "bgr", PixelGeometryBGRH},
		{"", "none", PixelGeometryUnknown},
		{"none", "rgb", PixelGeometryUnknown},
		{"bgr", "rgb", PixelGeometryBGRH},
		{"", "0", PixelGeometryUnknown},
		{"", "1", PixelGeometryRGBH},
		{"", "2", PixelGeometryBGRH},
		{"", "3", PixelGeometryRGBV},
		{"", "4", PixelGeometryBGRV},
		{"", "5", PixelGeometryUnknown},
		{"bogus", "vrgb", PixelGeometryRGBV},
		{"bogus", "bogus", PixelGeometryUnknown},
	} {
		if got := linuxPixelGeometryFromRGBA(one.xsettings, one.xresource); got != one.expected {
			t.Errorf("xsettings %q, xresource %q: expected %v, got %v", one.xsettings, one.xresource, one.expected, got)
		}
	}
}

// TestLinuxTextFitting verifies the mapping of the desktop's hint style settings: XSETTINGS wins over the X resource,
// slight hinting is the default, and only medium and full hinting on an unscaled display space glyphs by whole pixels.
func TestLinuxTextFitting(t *testing.T) {
	const full = "hintfull"
	none := textFitting{hinting: font.HintingNone}
	designed := textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}
	whole := textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic, wholePixels: true}
	for _, one := range []struct {
		xsettings string
		xresource string
		scale     float32
		expected  textFitting
	}{
		{"", "", 1, designed},
		{"hintnone", "", 1, none},
		{"hintslight", "", 1, designed},
		{"hintmedium", "", 1, whole},
		{full, "", 1, whole},
		{full, "", 1.25, designed},
		{full, "", 2, designed},
		{"hintnone", "", 2, none},
		{"", full, 1, whole},
		{"", "0", 1, none},
		{"", "1", 1, designed},
		{"", "2", 1, whole},
		{"", "3", 1, whole},
		{"hintslight", full, 1, designed},
		{"hintbogus", "hintnone", 1, none},
		{"hintbogus", "hintbogus", 1, designed},
	} {
		if got := *linuxTextFitting(one.xsettings, one.xresource, one.scale); got != one.expected {
			t.Errorf("xsettings %q, xresource %q, scale %v: expected %+v, got %+v", one.xsettings, one.xresource,
				one.scale, one.expected, got)
		}
	}
}

// TestLinuxUpdateTextFitting verifies that a change of the desktop's hinting is taken up while running, unless it also
// changes how glyphs are spaced, and that asking for what is already in use is no change.
func TestLinuxUpdateTextFitting(t *testing.T) {
	defer currentTextFitting.Store(currentTextFitting.Load())
	none := unhintedText()
	designed := &textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}
	whole := &textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic, wholePixels: true}
	for _, one := range []struct {
		from, to *textFitting
		name     string
		changed  bool
	}{
		{name: "hinting off", from: designed, to: none, changed: true},
		{name: "hinting on", from: none, to: designed, changed: true},
		{name: "no change", from: designed, to: new(*designed)},
		{name: "to whole pixels", from: designed, to: whole},
		{name: "from whole pixels", from: whole, to: none},
	} {
		currentTextFitting.Store(one.from)
		if got := linuxUpdateTextFitting(one.to); got != one.changed {
			t.Errorf("%s: expected %v, got %v", one.name, one.changed, got)
		}
		want := one.from
		if one.changed {
			want = one.to
		}
		if got := currentTextFitting.Load(); got != want {
			t.Errorf("%s: expected %+v, got %+v", one.name, want, got)
		}
	}
}

// TestLinuxTextGammaDefault verifies the platform's default, which the application gets without having to ask for it
// (outside a headless session, which pins its own): text is drawn uncorrected, as the rest of the desktop draws it.
func TestLinuxTextGammaDefault(t *testing.T) {
	if _, _, ok := parseTextGamma(os.Getenv(TextGammaEnvKey)); ok {
		t.Skip(TextGammaEnvKey + " has replaced the platform's default")
	}
	if gamma, contrast := TextGamma(); gamma != 1 || contrast != 0 {
		t.Errorf("expected a default gamma of 1 and no contrast, got %v and %v", gamma, contrast)
	}
}
