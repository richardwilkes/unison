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
	"math"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/richardwilkes/canvas/font"
)

// TextGammaEnvKey names the environment variable that replaces the platform's default for the gamma and contrast
// subpixel-anti-aliased text is corrected for. Its value is the gamma, optionally followed by a comma and the contrast,
// which is 0 when left out: "1.7" or "1.8,0.5". They mean what they do to SetTextGamma, which still overrides them. It
// is read whenever a window sets up its surface for text, so it replaces the correction of every display. A value that
// is not one or two non-negative numbers is ignored. A headless session does not consult it.
const TextGammaEnvKey = "UNISON_FONT_GAMMA"

// The gamma and contrast a headless session corrects text for, the font stack's own default, whatever the host's
// settings: like the session's fixed pixel geometry, they keep the pixels a test reads back from depending on the
// machine that runs it.
const (
	headlessTextGamma    = 0
	headlessTextContrast = 0.5
)

// textGammaOverride holds what SetTextGamma was given, or nil when it has not been called.
var textGammaOverride atomic.Pointer[[2]float32]

// resolveTextGamma returns the gamma and contrast text is corrected for where the platform would correct it with the
// given ones: SetTextGamma's, failing that TextGammaEnvKey's outside a headless session, and failing both the given
// ones.
func resolveTextGamma(gamma, contrast float32, headless bool) (resolvedGamma, resolvedContrast float32) {
	if chosen := textGammaOverride.Load(); chosen != nil {
		return chosen[0], chosen[1]
	}
	if !headless {
		if g, c, ok := parseTextGamma(os.Getenv(TextGammaEnvKey)); ok {
			return g, c
		}
	}
	return gamma, contrast
}

// parseTextGamma parses a value of TextGammaEnvKey.
func parseTextGamma(value string) (gamma, contrast float32, ok bool) {
	parts := strings.Split(value, ",")
	if len(parts) > 2 {
		return 0, 0, false
	}
	var parsed [2]float32
	for i, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 32)
		if err != nil || !(v >= 0) || math.IsInf(v, 0) {
			return 0, 0, false
		}
		parsed[i] = float32(v)
	}
	return parsed[0], parsed[1], true
}

// SetTextGamma sets the gamma and contrast subpixel-anti-aliased text is corrected for on every display. They are the
// two parameters the correcting tables of the font stack are built from: gamma is the exponent of the display's
// response, with zero standing for the sRGB curve, and contrast, from 0 through 1, thickens dark text.
//
// The correction exists because blending glyph coverage directly in encoded color values is not what the eye sees as
// that much coverage: at half coverage it emits about 59% of the light it should, which leaves light text on a dark
// background too thin and dark text on a pale one too heavy. How much of that to undo is a matter of matching the
// rest of the desktop, and so the default, unless TextGammaEnvKey gives another, is the platform's:
//
//   - Windows: derived from the ClearType settings of the display a window is on, the gamma and enhanced contrast the
//     ClearType tuner sets for it and DirectWrite draws with.
//   - Linux: a gamma of 1 and no contrast, which is no correction at all. FreeType hands its clients plain coverage
//     and leaves gamma to them, and neither Qt nor GTK applies any to ordinary text.
//   - macOS: the sRGB curve and a contrast of 0.5. It only matters where subpixel text is asked for through
//     SetTextPixelGeometry or TextPixelGeometryEnvKey, since text is otherwise anti-aliased in grayscale there, which
//     the correction does not apply to.
//
// A headless session corrects text for the sRGB curve and a contrast of 0.5 instead, whatever the host, unless this
// has been called.
//
// Each window redraws with the new correction. Call this on the UI thread, or before Start.
func SetTextGamma(gamma, contrast float32) {
	textGammaOverride.Store(&[2]float32{gamma, contrast})
	textSettingsChanged()
}

// ResetTextGamma undoes SetTextGamma, going back to the default. Like SetTextGamma, call it on the UI thread, or before
// Start.
func ResetTextGamma() {
	textGammaOverride.Store(nil)
	textSettingsChanged()
}

// TextGamma returns the gamma (zero for the sRGB curve) and contrast subpixel text is corrected for by default:
// SetTextGamma's, TextGammaEnvKey's or, failing both, the platform's for its primary display. A window on another
// display may be corrected for that display's settings instead. They are returned as the font stack stores them,
// clamped, and in Skia's steps: the gamma truncated to 1/64ths and the contrast rounded to 1/255ths, so 0.5 comes back
// as 128/255.
func TextGamma() (gamma, contrast float32) {
	gamma, contrast = apiDefaultTextGamma()
	gamma, contrast = resolveTextGamma(gamma, contrast, activeHeadless() != nil)
	correction := font.NewTextGamma(gamma, contrast, 1)
	return correction.Gamma(), correction.Contrast()
}
