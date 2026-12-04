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
	"testing"

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/xmath"
	"github.com/richardwilkes/unison/enums/hinting"
)

const textFittingSample = "The quick brown fox jumps over the lazy dog"

// TestTextFitting verifies that a Font that already exists follows a change of the text fitting, and that hinting
// leaves the spacing as designed unless whole pixels are asked for.
func TestTextFitting(t *testing.T) {
	c := check.New(t)
	defer currentTextFitting.Store(currentTextFitting.Load())
	f := SystemFont
	glyphs := f.RunesToGlyphs([]rune(textFittingSample))
	currentTextFitting.Store(unhintedText())
	designed := f.GlyphWidths(glyphs)
	width := f.SimpleWidth(textFittingSample)
	c.Equal(font.HintingNone, f.canvasFont().Hinting())

	for _, style := range []font.HintingStyle{font.HintingStyleClassic, font.HintingStyleClearType} {
		currentTextFitting.Store(&textFitting{hinting: font.HintingFull, style: style})
		c.Equal(font.HintingFull, f.canvasFont().Hinting())
		c.Equal(style, f.canvasFont().HintingStyle())
		c.Equal(designed, f.GlyphWidths(glyphs))
		c.Equal(width, f.SimpleWidth(textFittingSample))

		currentTextFitting.Store(&textFitting{hinting: font.HintingFull, style: style, wholePixels: true})
		whole := f.GlyphWidths(glyphs)
		c.NotEqual(designed, whole)
		for i, w := range whole {
			c.Equal(xmath.Round(w), w, "glyph %d", i)
			c.Equal(w, f.GlyphWidth(glyphs[i]), "glyph %d", i)
		}
	}
}

// TestSetTextHinting verifies that a Font that already exists is hinted as SetTextHinting asks and spaced as designed,
// even where the platform spaces it by whole pixels, until ResetTextHinting goes back to that.
func TestSetTextHinting(t *testing.T) {
	c := check.New(t)
	defer textHintingOverride.Store(nil)
	defer currentTextFitting.Store(currentTextFitting.Load())
	textHintingOverride.Store(nil)
	currentTextFitting.Store(unhintedText())
	c.Equal(hinting.None, TextHinting())
	designed := SystemFont.SimpleWidth(textFittingSample)
	currentTextFitting.Store(&textFitting{hinting: font.HintingFull, wholePixels: true})
	c.Equal(hinting.Classic, TextHinting())
	whole := SystemFont.SimpleWidth(textFittingSample)
	c.NotEqual(designed, whole)
	for _, one := range []struct {
		value hinting.Enum
		want  textFitting
	}{
		{value: hinting.None, want: textFitting{hinting: font.HintingNone}},
		{value: hinting.Classic, want: textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}},
		{value: hinting.ClearType, want: textFitting{hinting: font.HintingFull, style: font.HintingStyleClearType}},
	} {
		SetTextHinting(one.value)
		c.Equal(one.value, TextHinting())
		f := SystemFont.canvasFont()
		c.Equal(one.want.hinting, f.Hinting(), one.value.Key())
		c.Equal(one.want.style, f.HintingStyle(), one.value.Key())
		c.Equal(designed, SystemFont.SimpleWidth(textFittingSample), one.value.Key())
	}
	ResetTextHinting()
	c.Equal(hinting.Classic, TextHinting())
	c.Equal(whole, SystemFont.SimpleWidth(textFittingSample))
}

// TestHeadlessSetTextHinting verifies that SetTextHinting and ResetTextHinting reach a window that has already drawn,
// and that what was set outlasts the session, as the other text settings do.
func TestHeadlessSetTextHinting(t *testing.T) {
	c := check.New(t)
	defer textHintingOverride.Store(nil)
	screen := startHeadlessTest(t, HeadlessConfig{Width: 400, Height: 100})
	var w *Window
	c.True(screen.Do(func() {
		w = newHeadlessTestWindow(t, "hinting", geom.NewRect(0, 0, 400, 50))
		label := NewLabel()
		label.SetTitle(textFittingSample)
		w.SetContent(label)
	}))
	unhinted := screen.CaptureWindow(w)
	c.True(screen.Do(func() {
		c.Equal(hinting.None, TextHinting())
		SetTextHinting(hinting.ClearType)
	}))
	c.NotEqual(unhinted.Pix, screen.CaptureWindow(w).Pix)
	c.True(screen.Do(ResetTextHinting))
	c.Equal(unhinted.Pix, screen.CaptureWindow(w).Pix)
	c.True(screen.Do(func() { SetTextHinting(hinting.ClearType) }))
	c.True(screen.Quit())
	c.Equal(hinting.ClearType, TextHinting())
}

// TestTextHintingEnv verifies the values TextHintingEnvKey takes, that anything else leaves the platform's fitting in
// place, and that SetTextHinting overrides it.
func TestTextHintingEnv(t *testing.T) {
	c := check.New(t)
	none := unhintedText()
	classic := &textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}
	clearType := &textFitting{hinting: font.HintingFull, style: font.HintingStyleClearType}
	for _, one := range []struct {
		want  *textFitting
		value string
	}{
		{value: "NONE", want: none},
		{value: " None ", want: none},
		{value: "classic", want: classic},
		{value: "ClearType", want: clearType},
		{value: ""},
		{value: "full"},
		{value: "slight"},
		{value: "0"},
	} {
		c.Equal(one.want, textFittingFromEnv(one.value), "%q", one.value)
		t.Setenv(TextHintingEnvKey, one.value)
		want := one.want
		if want == nil {
			want = nativeTextFitting()
		}
		c.Equal(want, defaultTextFitting(), "%q", one.value)
	}
	defer textHintingOverride.Store(nil)
	defer currentTextFitting.Store(currentTextFitting.Load())
	t.Setenv(TextHintingEnvKey, "classic")
	currentTextFitting.Store(defaultTextFitting())
	ResetTextHinting()
	c.Equal(hinting.Classic, TextHinting())
	SetTextHinting(hinting.None)
	c.Equal(hinting.None, TextHinting())
}

// TestHeadlessTextFitting verifies that text is measured the same in a headless session however the host fits it, and
// that the host's fitting is back when the session ends.
func TestHeadlessTextFitting(t *testing.T) {
	c := check.New(t)
	defer currentTextFitting.Store(currentTextFitting.Load())
	currentTextFitting.Store(unhintedText())
	want := SystemFont.SimpleWidth(textFittingSample)
	host := &textFitting{hinting: font.HintingFull, wholePixels: true}
	currentTextFitting.Store(host)
	c.NotEqual(want, SystemFont.SimpleWidth(textFittingSample))
	screen := startHeadlessTest(t, HeadlessConfig{Width: 100, Height: 100})
	var got float32
	c.True(screen.Do(func() { got = SystemFont.SimpleWidth(textFittingSample) }))
	c.Equal(want, got)
	c.True(screen.Quit())
	c.Equal(host, currentTextFitting.Load())
}
