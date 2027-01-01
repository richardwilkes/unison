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
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
)

// TestRegisterFontRefusesFontThatWillNotLoad verifies that a font whose damage only shows once its glyphs are loaded is
// refused, rather than registered without any glyphs.
func TestRegisterFontRefusesFontThatWillNotLoad(t *testing.T) {
	c := check.New(t)
	data, err := fontFS.ReadFile("resources/fonts/Roboto - Regular.ttf")
	c.NoError(err)

	// Cut the 'glyf' table short, so that 'loca' points past its end.
	data = bytes.Clone(data)
	entry := bytes.Index(data, []byte("glyf"))
	c.True(entry > 0, "expected the font to have a 'glyf' table")
	binary.BigEndian.PutUint32(data[entry+12:], 1)

	c.NotNil(CreateFontFace(data), "the damage should not show until the glyphs are loaded")
	_, err = RegisterFont(data)
	c.HasError(err)
}
