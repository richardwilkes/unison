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

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/unison/enums/blendmode"
	"github.com/richardwilkes/unison/enums/paintstyle"
)

// TestColorFilteredInkAddsToFiltersBeneath verifies that a ColorFilteredInk applies its filter on top of any the ink it
// wraps already applies, even through an IndirectInk, rather than in place of it.
func TestColorFilteredInkAddsToFiltersBeneath(t *testing.T) {
	halfRed := &ColorFilteredInk{OriginalInk: Red, ColorFilter: Alpha50Filter()}
	blueTint := &ColorFilteredInk{OriginalInk: Red, ColorFilter: NewBlendColorFilter(Blue, blendmode.SrcIn)}
	for _, tc := range []struct {
		ink  Ink
		name string
		want [4]uint32 // Premultiplied red, green, blue and alpha.
	}{
		{name: "one filter", ink: halfRed, want: [4]uint32{128, 0, 0, 128}},
		{
			// The luminance of red, 0.2126, at 30% of 50% alpha.
			name: "grayscale over alpha",
			ink:  &ColorFilteredInk{OriginalInk: halfRed, ColorFilter: Grayscale30Filter()},
			want: [4]uint32{8, 8, 8, 38},
		},
		{
			name: "through an IndirectInk",
			ink:  &ColorFilteredInk{OriginalInk: &IndirectInk{Target: halfRed}, ColorFilter: Grayscale30Filter()},
			want: [4]uint32{8, 8, 8, 38},
		},
		{
			// The luminance of blue, 0.0722, at 30% alpha: the tint comes first.
			name: "grayscale over a tint",
			ink:  &ColorFilteredInk{OriginalInk: blueTint, ColorFilter: Grayscale30Filter()},
			want: [4]uint32{6, 6, 6, 77},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			cnv, pix := newPixmapCanvas(4, 4)
			rect := geom.NewRect(0, 0, 4, 4)
			cnv.DrawRect(rect, tc.ink.Paint(cnv, rect, paintstyle.Fill))
			px := pix.Pix[2*int(pix.RowPixels)+2]
			got := [4]uint32{px & 0xFF, (px >> 8) & 0xFF, (px >> 16) & 0xFF, px >> 24}
			near := true
			for i := range got {
				near = near && max(got[i], tc.want[i])-min(got[i], tc.want[i]) <= 2
			}
			c.True(near, "expected %v, got %v", tc.want, got)
		})
	}
}

// inkPaintSink keeps the paints TestColorFilteredInkAllocatesNothingOverItsInk makes from being optimized away.
var inkPaintSink *Paint

// TestColorFilteredInkAllocatesNothingOverItsInk verifies that filtering an ink that has no filter of its own costs no
// allocation beyond what the ink itself makes.
func TestColorFilteredInkAllocatesNothingOverItsInk(t *testing.T) {
	c := check.New(t)
	rect := geom.NewRect(0, 0, 4, 4)
	allocs := func(ink Ink) float64 {
		return testing.AllocsPerRun(100, func() { inkPaintSink = ink.Paint(nil, rect, paintstyle.Fill) })
	}
	plain := allocs(Red)
	c.Equal(plain, allocs(&ColorFilteredInk{OriginalInk: Red, ColorFilter: Alpha30Filter()}))
}
