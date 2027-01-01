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

	"github.com/richardwilkes/canvas/font"
	"github.com/richardwilkes/toolbox/v3/check"
)

// TestFontsRequestSubpixelEdging verifies that every Font asks for subpixel text whatever the display's layout, the
// system fonts made at package initialization included, so that SetTextPixelGeometry reaches them too.
func TestFontsRequestSubpixelEdging(t *testing.T) {
	c := check.New(t)
	SetTextPixelGeometry(PixelGeometryUnknown)
	defer ResetTextPixelGeometry()
	c.Equal(font.EdgingSubpixelAntiAlias, LabelFont.canvasFont().Edging())
	c.Equal(font.EdgingSubpixelAntiAlias, LabelFont.Face().Font(12).canvasFont().Edging())
}
