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
	checkenum "github.com/richardwilkes/unison/enums/check"
	"github.com/richardwilkes/unison/enums/side"
)

// TestWidgetFadesKeepTheirInksFilters verifies that the parts widgets fade when disabled or idle are faded on top of
// any color filter their ink already applies: red at half strength, faded by a further 30%, is drawn at 15%, and in
// gray where the widget is disabled.
func TestWidgetFadesKeepTheirInksFilters(t *testing.T) {
	halfRed := &ColorFilteredInk{OriginalInk: Red, ColorFilter: Alpha50Filter()}
	box := geom.NewRect(0, 0, 16, 16)
	for _, tc := range []struct {
		draw func(cnv *Canvas)
		at   *geom.Point // Where to look, when not at the most opaque pixel.
		name string
		gray bool
	}{
		{
			name: "disabled check box",
			gray: true,
			draw: func(cnv *Canvas) {
				c := NewCheckBox()
				c.State = checkenum.Mixed // A horizontal stroke, which covers whole pixels.
				c.SetEnabled(false)
				c.drawCheck(cnv, box, 1, halfRed, Transparent, Transparent)
			},
		},
		{
			name: "disabled radio button",
			gray: true,
			draw: func(cnv *Canvas) {
				r := NewRadioButton()
				NewGroup(r).Select(r)
				r.SetEnabled(false)
				r.drawRadio(cnv, box, 1, halfRed, Transparent, Transparent)
			},
		},
		{
			name: "disabled popup menu",
			gray: true,
			draw: func(cnv *Canvas) {
				// With nothing selected, the triangle is all that is drawn.
				p := NewPopupMenu[string]()
				p.BackgroundInk = Transparent
				p.EdgeInk = Transparent
				p.OnBackgroundInk = halfRed
				p.SetEnabled(false)
				p.SetFrameRect(geom.NewRect(0, 0, 32, 20))
				p.DefaultDraw(cnv, p.ContentRect(true))
			},
		},
		{
			name: "disabled table column header",
			gray: true,
			draw: func(cnv *Canvas) {
				// Without a title, the sort indicator is all that is drawn.
				h := NewTableColumnHeader[*axHeaderRow]("", "", nil)
				h.OnBackgroundInk = halfRed
				h.SetSortState(SortState{Order: 0, Ascending: true, Sortable: true})
				h.SetEnabled(false)
				h.SetFrameRect(geom.NewRect(0, 0, 32, 20))
				h.DefaultDraw(cnv, h.ContentRect(true))
			},
		},
		{
			// Looked at inside the outline drawn at full strength around the faded area.
			name: "dock drop area",
			at:   &geom.Point{X: 16, Y: 8},
			draw: func(cnv *Canvas) {
				d, dc := newTestDockContainer(newTestDockable("one"))
				d.DropAreaInk = halfRed
				dc.SetFrameRect(geom.NewRect(0, 0, 32, 32))
				d.dragDockable = newTestDockable("two")
				d.dragOverNode = dc
				d.dragSide = side.Top
				d.DefaultDrawOver(cnv, geom.NewRect(0, 0, 32, 32))
			},
		},
		{
			name: "idle scroll bar thumb",
			draw: func(cnv *Canvas) {
				s := NewScrollBar(false)
				s.ThumbInk = halfRed
				s.EdgeInk = Transparent
				s.SetFrameRect(geom.NewRect(0, 0, 16, 32))
				s.SetRange(0, 16, 32)
				s.DefaultDraw(cnv, s.ContentRect(true))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			cnv, pix := newPixmapCanvas(32, 32)
			tc.draw(cnv)
			var px uint32
			if tc.at != nil {
				px = pix.Pix[int(tc.at.Y)*int(pix.RowPixels)+int(tc.at.X)]
			} else {
				for _, one := range pix.Pix {
					if one>>24 > px>>24 {
						px = one
					}
				}
			}
			alpha := px >> 24
			c.True(alpha >= 35 && alpha <= 41, "expected an alpha of 15%% (38), got %d in 0x%08X", alpha, px)
			r, g, b := px&0xFF, (px>>8)&0xFF, (px>>16)&0xFF
			if tc.gray {
				c.True(max(r, g, b)-min(r, g, b) <= 2, "expected gray, got 0x%08X", px)
			} else {
				c.True(r != 0 && g == 0 && b == 0, "expected red, got 0x%08X", px)
			}
		})
	}
}
