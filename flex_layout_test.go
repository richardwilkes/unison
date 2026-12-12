// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package unison_test

import (
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/xmath"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
)

// fixedPanel returns a panel whose minimum, preferred, and maximum sizes are all the given size.
func fixedPanel(width, height float32) *unison.Panel {
	return sizedPanel(geom.NewSize(width, height), geom.NewSize(width, height))
}

// sizedPanel returns a panel that reports the given minimum and preferred sizes, ignoring any hint.
func sizedPanel(minSize, prefSize geom.Size) *unison.Panel {
	p := unison.NewPanel()
	p.SetSizer(func(_ geom.Size) (mn, pref, mx geom.Size) {
		return minSize, prefSize, unison.MaxSize(prefSize)
	})
	return p
}

// wrappingPanel returns a panel that sizes itself like a run of text in a scroller: length wide on one line of
// lineHeight, wrapped into as many lines as a hinted width requires, and able to shrink to half its height.
func wrappingPanel(length, lineHeight float32) *unison.Panel {
	p := unison.NewPanel()
	p.SetSizer(func(hint geom.Size) (mn, pref, mx geom.Size) {
		pref = geom.NewSize(length, lineHeight)
		if hint.Width > 0 {
			pref = geom.NewSize(hint.Width, xmath.Ceil(length/hint.Width)*lineHeight)
		}
		return geom.NewSize(1, pref.Height/2), pref, unison.MaxSize(pref)
	})
	return p
}

// newFlexParent creates a parent panel with the supplied FlexLayout and children attached.
func newFlexParent(layout *unison.FlexLayout, children ...*unison.Panel) *unison.Panel {
	parent := unison.NewPanel()
	parent.SetLayout(layout)
	for _, child := range children {
		parent.AddChild(child)
	}
	return parent
}

func TestFlexLayoutZeroColumns(t *testing.T) {
	c := check.New(t)
	parent := newFlexParent(&unison.FlexLayout{}, fixedPanel(100, 20), fixedPanel(50, 30))
	minSize, prefSize, maxSize := parent.Sizes(geom.Size{})
	c.Equal(geom.Size{}, minSize)
	c.Equal(geom.Size{}, prefSize)
	c.Equal(unison.MaxSize(geom.Size{}), maxSize)

	// PerformLayout with zero columns must not touch the children.
	parent.SetFrameRect(geom.NewRect(0, 0, 200, 200))
	parent.ValidateLayout()
	c.Equal(geom.Rect{}, parent.Children()[0].FrameRect())
	c.Equal(geom.Rect{}, parent.Children()[1].FrameRect())
}

// TestFlexLayoutPreferredSizes checks that the preferred size of a two-column layout sums the widest cell of each
// column and the tallest cell of each row, plus the spacing between them.
func TestFlexLayoutPreferredSizes(t *testing.T) {
	for _, tc := range []struct {
		layout *unison.FlexLayout
		name   string
		want   geom.Size
	}{
		{layout: &unison.FlexLayout{Columns: 2}, name: "no spacing", want: geom.NewSize(150, 70)},
		// Widths: 100 + 50 + one 4px gap = 154. Heights: 30 + 40 + one 6px gap = 76.
		{
			layout: &unison.FlexLayout{Columns: 2, HSpacing: 4, VSpacing: 6},
			name:   "spacing",
			want:   geom.NewSize(154, 76),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			// Two columns, two rows. Column widths are the max of their cells; row heights likewise.
			parent := newFlexParent(
				tc.layout,
				fixedPanel(100, 20),
				fixedPanel(50, 30),
				fixedPanel(60, 40),
				fixedPanel(30, 10),
			)
			_, prefSize, maxSize := parent.Sizes(geom.Size{})
			c.Equal(tc.want, prefSize)
			c.True(maxSize.Width >= unison.DefaultMaxSize)
			c.True(maxSize.Height >= unison.DefaultMaxSize)
		})
	}
}

func TestFlexLayoutMinimumSizes(t *testing.T) {
	c := check.New(t)
	parent := newFlexParent(
		&unison.FlexLayout{Columns: 1},
		sizedPanel(geom.NewSize(50, 10), geom.NewSize(100, 20)),
	)
	minSize, prefSize, _ := parent.Sizes(geom.Size{})
	c.Equal(geom.NewSize(50, 10), minSize)
	c.Equal(geom.NewSize(100, 20), prefSize)
}

func TestFlexLayoutNegativeSpacingClamped(t *testing.T) {
	c := check.New(t)
	layout := &unison.FlexLayout{Columns: 2, HSpacing: -10, VSpacing: -10}
	parent := newFlexParent(layout, fixedPanel(100, 20), fixedPanel(50, 30))
	_, prefSize, _ := parent.Sizes(geom.Size{})
	c.Equal(geom.NewSize(150, 30), prefSize)
	// The layout clamps the negative spacing back to zero as a side effect.
	c.Equal(float32(0), layout.HSpacing)
	c.Equal(float32(0), layout.VSpacing)
}

func TestFlexLayoutEqualColumns(t *testing.T) {
	c := check.New(t)
	parent := newFlexParent(
		&unison.FlexLayout{Columns: 2, EqualColumns: true},
		fixedPanel(100, 20),
		fixedPanel(40, 20),
	)
	_, prefSize, _ := parent.Sizes(geom.Size{})
	// Both columns take the widest column's width (100), so the total is 200 rather than 140.
	c.Equal(geom.NewSize(200, 20), prefSize)
}

func TestFlexLayoutHSpan(t *testing.T) {
	c := check.New(t)
	spanning := fixedPanel(200, 20)
	data := &unison.FlexLayoutData{HSpan: 2, VSpan: 1, HAlign: align.Start, VAlign: align.Middle}
	spanning.SetLayoutData(data)
	parent := newFlexParent(
		&unison.FlexLayout{Columns: 2},
		spanning,
		fixedPanel(30, 10),
		fixedPanel(30, 10),
	)
	_, prefSize, _ := parent.Sizes(geom.Size{})
	// The spanning child forces the combined width of the two columns to 200.
	c.Equal(float32(200), prefSize.Width)
}

func TestFlexLayoutBorderInsets(t *testing.T) {
	c := check.New(t)
	parent := newFlexParent(&unison.FlexLayout{Columns: 1}, fixedPanel(100, 20))
	parent.SetBorder(unison.NewEmptyBorder(geom.NewUniformInsets(5)))
	_, prefSize, _ := parent.Sizes(geom.Size{})
	// 5px on every side adds 10 to each dimension.
	c.Equal(geom.NewSize(110, 30), prefSize)
}

func TestFlexLayoutPerformLayoutPositions(t *testing.T) {
	c := check.New(t)
	a := fixedPanel(100, 20)
	b := fixedPanel(50, 30)
	d := fixedPanel(30, 10)
	dParent := fixedPanel(60, 40)
	// Give d an explicit End vertical alignment to exercise that branch.
	d.SetLayoutData(&unison.FlexLayoutData{HSpan: 1, VSpan: 1, HAlign: align.Start, VAlign: align.End})
	parent := newFlexParent(&unison.FlexLayout{Columns: 2, HSpacing: 4, VSpacing: 6}, a, b, dParent, d)

	_, prefSize, _ := parent.Sizes(geom.Size{})
	parent.SetFrameRect(geom.NewRect(0, 0, prefSize.Width, prefSize.Height))
	parent.ValidateLayout()

	// Column widths: [100, 50]; row heights: [30, 40]; spacing 4 horizontal, 6 vertical.
	c.Equal(geom.NewRect(0, 5, 100, 20), a.FrameRect())  // VAlign middle in a 30-tall row
	c.Equal(geom.NewRect(104, 0, 50, 30), b.FrameRect()) // fills its row height
	c.Equal(geom.NewRect(0, 36, 60, 40), dParent.FrameRect())
	c.Equal(geom.NewRect(104, 66, 30, 10), d.FrameRect()) // VAlign end at the bottom of the 40-tall row
}

func TestFlexLayoutFillAndGrab(t *testing.T) {
	c := check.New(t)
	child := fixedPanel(50, 20)
	child.SetLayoutData(&unison.FlexLayoutData{
		HSpan:  1,
		VSpan:  1,
		HAlign: align.Fill,
		VAlign: align.Fill,
		HGrab:  true,
		VGrab:  true,
	})
	parent := newFlexParent(&unison.FlexLayout{Columns: 1}, child)
	parent.SetFrameRect(geom.NewRect(0, 0, 200, 100))
	parent.ValidateLayout()
	// A grabbing, filling child expands to consume all available space.
	c.Equal(geom.NewRect(0, 0, 200, 100), child.FrameRect())
}

// TestFlexLayoutHGrabMinWidthNextToFixedColumn checks that a shrinking grabbing column stops at its explicit
// MinSize.Width rather than collapsing to the available width, both alone and beside a fixed column that keeps its own.
func TestFlexLayoutHGrabMinWidthNextToFixedColumn(t *testing.T) {
	for _, tc := range []struct {
		name       string
		prefWidth  float32
		minWidth   float32
		frameWidth float32
		fixed      bool
	}{
		{name: "alone", prefWidth: 200, minWidth: 100, frameWidth: 60},
		{name: "next to a fixed column", prefWidth: 150, minWidth: 80, frameWidth: 100, fixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			field := sizedPanel(geom.NewSize(10, 20), geom.NewSize(tc.prefWidth, 20))
			field.SetLayoutData(&unison.FlexLayoutData{
				MinSize: geom.NewSize(tc.minWidth, 0),
				HSpan:   1,
				VSpan:   1,
				HAlign:  align.Fill,
				VAlign:  align.Middle,
				HGrab:   true,
			})
			children := []*unison.Panel{field}
			var label *unison.Panel
			if tc.fixed {
				label = fixedPanel(40, 20)
				children = []*unison.Panel{label, field}
			}
			parent := newFlexParent(&unison.FlexLayout{Columns: len(children)}, children...)
			parent.SetFrameRect(geom.NewRect(0, 0, tc.frameWidth, 40))
			parent.ValidateLayout()
			// Only the grabbing column shrinks, and it floors at its MinSize.Width.
			if label != nil {
				c.Equal(float32(40), label.FrameRect().Width)
			}
			c.Equal(tc.minWidth, field.FrameRect().Width)
		})
	}
}

// TestFlexLayoutHintedChildHeightMatchesItsWidth checks that a child given a SizeHint.Width but no SizeHint.Height is
// as tall as it asks to be at the width it is laid out at, and that the layout's sizes, taken without a width, agree.
func TestFlexLayoutHintedChildHeightMatchesItsWidth(t *testing.T) {
	for _, tc := range []struct {
		above     *unison.Panel
		name      string
		wantFrame geom.Rect
		wantMin   geom.Size
		wantPref  geom.Size
		minHeight float32
		hAlign    align.Enum
	}{
		{
			name:      "filling a column of that width",
			hAlign:    align.Fill,
			wantMin:   geom.NewSize(100, 20),
			wantPref:  geom.NewSize(100, 40),
			wantFrame: geom.NewRect(0, 0, 100, 40),
		},
		{
			name:      "start-aligned in a wider column",
			above:     fixedPanel(200, 20),
			hAlign:    align.Start,
			wantMin:   geom.NewSize(200, 40),
			wantPref:  geom.NewSize(200, 60),
			wantFrame: geom.NewRect(0, 20, 100, 40),
		},
		{
			// At the column's width of 200, the child needs half the height it does at the hinted 100.
			name:      "filling a wider column",
			above:     fixedPanel(200, 20),
			hAlign:    align.Fill,
			wantMin:   geom.NewSize(200, 30),
			wantPref:  geom.NewSize(200, 40),
			wantFrame: geom.NewRect(0, 20, 200, 20),
		},
		{
			name:      "floored at its MinSize.Height",
			hAlign:    align.Fill,
			minHeight: 50,
			wantMin:   geom.NewSize(100, 50),
			wantPref:  geom.NewSize(100, 50),
			wantFrame: geom.NewRect(0, 0, 100, 50),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			// Four lines at the hinted width of 100, but one line without a width.
			child := wrappingPanel(400, 10)
			child.SetLayoutData(&unison.FlexLayoutData{
				SizeHint: geom.NewSize(100, 0),
				MinSize:  geom.NewSize(0, tc.minHeight),
				HAlign:   tc.hAlign,
			})
			var children []*unison.Panel
			if tc.above != nil {
				children = append(children, tc.above)
			}
			parent := newFlexParent(&unison.FlexLayout{Columns: 1}, append(children, child)...)
			minSize, prefSize, _ := parent.Sizes(geom.Size{})
			c.Equal(tc.wantMin, minSize)
			c.Equal(tc.wantPref, prefSize)
			parent.SetFrameRect(geom.NewRect(0, 0, tc.wantPref.Width, 100))
			parent.ValidateLayout()
			c.Equal(tc.wantFrame, child.FrameRect())
		})
	}
}

func TestFlexLayoutHGrabWithoutMinWidthShrinksFreely(t *testing.T) {
	c := check.New(t)
	child := sizedPanel(geom.NewSize(50, 20), geom.NewSize(200, 20))
	child.SetLayoutData(&unison.FlexLayoutData{
		HSpan:  1,
		VSpan:  1,
		HAlign: align.Fill,
		VAlign: align.Fill,
		HGrab:  true,
	})
	parent := newFlexParent(&unison.FlexLayout{Columns: 1}, child)
	parent.SetFrameRect(geom.NewRect(0, 0, 30, 40))
	parent.ValidateLayout()
	// Without an explicit MinSize.Width, a grabbing column shrinks to the available space, matching how
	// adjustRowHeights treats VGrab rows without an explicit MinSize.Height.
	c.Equal(float32(30), child.FrameRect().Width)
}

// TestFlexLayoutHGrabSpanMinWidthNextToFixedColumns checks that a shrinking column-spanning grabbing child stops at its
// explicit MinSize.Width just as an unspanned one does, both alone and above fixed cells.
func TestFlexLayoutHGrabSpanMinWidthNextToFixedColumns(t *testing.T) {
	for _, tc := range []struct {
		name     string
		minWidth float32
		fixed    bool
	}{
		{name: "alone", minWidth: 100},
		{name: "above fixed cells", minWidth: 150, fixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			spanning := sizedPanel(geom.NewSize(10, 20), geom.NewSize(200, 20))
			spanning.SetLayoutData(&unison.FlexLayoutData{
				MinSize: geom.NewSize(tc.minWidth, 0),
				HSpan:   2,
				VSpan:   1,
				HAlign:  align.Fill,
				VAlign:  align.Fill,
				HGrab:   true,
			})
			children := []*unison.Panel{spanning}
			var first, second *unison.Panel
			if tc.fixed {
				first = fixedPanel(50, 20)
				second = fixedPanel(50, 20)
				children = append(children, first, second)
			}
			parent := newFlexParent(&unison.FlexLayout{Columns: 2}, children...)
			parent.SetFrameRect(geom.NewRect(0, 0, 60, 60))
			parent.ValidateLayout()
			// With fixed cells, the two columns can't shrink below them in the second row either, and the spanning
			// child's minimum widens the grabbing column enough to reach it across the span.
			c.Equal(tc.minWidth, spanning.FrameRect().Width)
			if tc.fixed {
				c.Equal(geom.NewRect(0, 20, 50, 20), first.FrameRect())
				// The second column absorbed the rest of the span's minimum, so its cell starts at 50 and runs to 150.
				c.Equal(float32(50), second.FrameRect().X)
				c.Equal(float32(50), second.FrameRect().Width)
			}
		})
	}
}

func TestFlexLayoutColumnDistributionTerminates(t *testing.T) {
	c := check.New(t)
	// Three grabbing columns sized so that the per-column delta is under half an ulp of each column's width: the
	// additions round away and the total oscillates rather than converging on the available width. The loop has to
	// give up on its own instead of spinning forever.
	const columnWidth = float32(1 << 20)
	children := make([]*unison.Panel, 3)
	for i := range children {
		children[i] = fixedPanel(columnWidth, 20)
		children[i].SetLayoutData(&unison.FlexLayoutData{
			HSpan:  1,
			VSpan:  1,
			HAlign: align.Fill,
			VAlign: align.Fill,
			HGrab:  true,
		})
	}
	parent := newFlexParent(&unison.FlexLayout{Columns: 3}, children...)
	parent.SetFrameRect(geom.NewRect(0, 0, columnWidth*3+0.25, 40))
	layoutWithinTimeout(t, parent)
	for _, child := range children {
		c.True(child.FrameRect().Width >= columnWidth)
		c.True(child.FrameRect().Width <= columnWidth+1)
	}
}

func TestFlexLayoutRowDistributionTerminates(t *testing.T) {
	c := check.New(t)
	// The row-height counterpart of TestFlexLayoutColumnDistributionTerminates.
	const rowHeight = float32(1 << 20)
	children := make([]*unison.Panel, 3)
	for i := range children {
		children[i] = fixedPanel(20, rowHeight)
		children[i].SetLayoutData(&unison.FlexLayoutData{
			HSpan:  1,
			VSpan:  1,
			HAlign: align.Fill,
			VAlign: align.Fill,
			VGrab:  true,
		})
	}
	parent := newFlexParent(&unison.FlexLayout{Columns: 1}, children...)
	parent.SetFrameRect(geom.NewRect(0, 0, 40, rowHeight*3+0.25))
	layoutWithinTimeout(t, parent)
	for _, child := range children {
		c.True(child.FrameRect().Height >= rowHeight)
		c.True(child.FrameRect().Height <= rowHeight+1)
	}
}

// layoutWithinTimeout validates the panel's layout, failing the test rather than hanging it if the layout does not
// complete promptly.
func layoutWithinTimeout(t *testing.T, parent *unison.Panel) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		parent.ValidateLayout()
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("layout failed to converge")
	}
}

// TestFlexLayoutAlignWithinTarget checks where the layout's HAlign and VAlign place its content within a larger target.
func TestFlexLayoutAlignWithinTarget(t *testing.T) {
	for _, tc := range []struct {
		name      string
		want      geom.Rect
		alignment align.Enum
	}{
		// The content is centered: (100-50)/2 = 25, (60-20)/2 = 20.
		{name: "middle", want: geom.NewRect(25, 20, 50, 20), alignment: align.Middle},
		{name: "end", want: geom.NewRect(50, 40, 50, 20), alignment: align.End},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			child := fixedPanel(50, 20)
			parent := newFlexParent(&unison.FlexLayout{Columns: 1, HAlign: tc.alignment, VAlign: tc.alignment}, child)
			parent.SetFrameRect(geom.NewRect(0, 0, 100, 60))
			parent.ValidateLayout()
			c.Equal(tc.want, child.FrameRect())
		})
	}
}
