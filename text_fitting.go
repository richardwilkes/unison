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
	"strings"
	"sync/atomic"

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/unison/enums/hinting"
)

// TextHintingEnvKey names the environment variable that replaces the platform's way of hinting text: "none" draws
// glyphs from their outlines as designed, as on macOS; "classic" fits them to the pixel grid with the font's own
// instructions as FreeType runs them, as on Linux; and "cleartype" does so as DirectWrite runs them for ClearType, as on
// Windows. Glyphs are spaced as designed with each of them. Case is ignored, as is any other value. It only changes the
// default: SetTextHinting still has the last word. It is read as the application starts and, on Linux, whenever the
// desktop's settings change. A headless session ignores it.
const TextHintingEnvKey = "UNISON_FONT_HINTING"

// textFitting is how glyphs are fitted to the pixel grid.
type textFitting struct {
	hinting font.Hinting
	style   font.HintingStyle
	// wholePixels has glyphs advance by whole pixels rather than as designed.
	wholePixels bool
}

// currentTextFitting is how every Font fits its glyphs unless SetTextHinting has been called. It is defaultTextFitting,
// set as the package initializes, then again on Linux when startup has asked the desktop for its settings and when they
// change, unless that would also space glyphs differently (see linuxUpdateTextFitting). A headless session replaces it
// with unhintedText, so that text has the same size on every host.
var currentTextFitting atomic.Pointer[textFitting]

// textHintingOverride holds what SetTextHinting asked for, or nil when it has not been called.
var textHintingOverride atomic.Pointer[textFitting]

// SetTextHinting overrides how glyphs are fitted to the pixel grid. The default, unless TextHintingEnvKey gives another,
// is the way the platform's own text is, or not at all in a headless session.
//
// Glyphs are spaced as designed with every value, as they are by default other than on an unscaled Linux desktop set to
// medium or full hinting, which spaces them by whole pixels. There, this changes the width of text, but not of a Text
// that already exists nor of a layout already done, so call it before creating either.
//
// Each window redraws with the new hinting. Call this on the UI thread, or before Start.
func SetTextHinting(value hinting.Enum) {
	textHintingOverride.Store(hintedText(value))
	textSettingsChanged()
}

// ResetTextHinting undoes SetTextHinting, going back to the default. Like SetTextHinting, call it on the UI thread, or
// before Start, and before creating any text.
func ResetTextHinting() {
	textHintingOverride.Store(nil)
	textSettingsChanged()
}

// TextHinting returns how glyphs are fitted to the pixel grid: SetTextHinting's way, TextHintingEnvKey's or, failing
// both, the platform's. On Linux, the desktop's settings are not known until Start has connected to the display.
func TextHinting() hinting.Enum {
	fitting := activeTextFitting()
	switch {
	case fitting.hinting == font.HintingNone:
		return hinting.None
	case fitting.style == font.HintingStyleClearType:
		return hinting.ClearType
	default:
		return hinting.Classic
	}
}

// activeTextFitting is the fitting to measure and draw text with: SetTextHinting's or, failing that, the current one.
func activeTextFitting() *textFitting {
	if fitting := textHintingOverride.Load(); fitting != nil {
		return fitting
	}
	return currentTextFitting.Load()
}

// defaultTextFitting imitates the platform's own text (nativeTextFitting), unless TextHintingEnvKey asks for something
// else.
func defaultTextFitting() *textFitting {
	if fitting := textFittingFromEnv(os.Getenv(TextHintingEnvKey)); fitting != nil {
		return fitting
	}
	return nativeTextFitting()
}

// textFittingFromEnv returns the fitting a value of TextHintingEnvKey asks for, or nil if it asks for none.
func textFittingFromEnv(value string) *textFitting {
	value = strings.TrimSpace(value)
	for _, one := range hinting.All {
		if strings.EqualFold(one.Key(), value) {
			return hintedText(one)
		}
	}
	return nil
}

// hintedText hints glyphs the given way and spaces them as designed.
func hintedText(value hinting.Enum) *textFitting {
	switch value {
	case hinting.Classic:
		return &textFitting{hinting: font.HintingFull, style: font.HintingStyleClassic}
	case hinting.ClearType:
		return &textFitting{hinting: font.HintingFull, style: font.HintingStyleClearType}
	default:
		return unhintedText()
	}
}

// unhintedText draws glyphs from their outlines and spaces them as designed.
func unhintedText() *textFitting {
	return &textFitting{hinting: font.HintingNone}
}

// fittedFont is a canvas font set up for a textFitting.
type fittedFont struct {
	fitting *textFitting
	font    *font.Font
}
