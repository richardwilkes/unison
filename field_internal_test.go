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
	"slices"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/xmath"
	"github.com/richardwilkes/unison/enums/align"
	"github.com/richardwilkes/unison/enums/mod"
)

// TestFieldAutoScrollBottomOverflowTracksSelectionStart verifies that when a selection is being extended backward
// (anchor at the end) and its start lies below the visible area, autoScroll brings the start of the selection into
// view. A copy-paste bug used to make this case scroll the end of the selection into view instead.
func TestFieldAutoScrollBottomOverflowTracksSelectionStart(t *testing.T) {
	c := check.New(t)
	f := NewMultiLineField()
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = "line" // Every line is 5 runes long, counting its newline, so line i starts at rune i*5.
	}
	f.SetText(strings.Join(lines, "\n"))
	var insets geom.Insets
	if b := f.Border(); b != nil {
		insets = b.Insets()
	}
	lineHeight := f.Font.LineHeight()
	f.SetFrameRect(geom.NewRect(0, 0, 200+insets.Width(), 2*lineHeight+insets.Height()))

	// Scroll back to the top with the caret at the start.
	f.SetSelectionToStart()
	c.Equal(float32(0), f.ScrollOffset().Y)

	// Extend the selection backward from an anchor at the end of line 8 to the start of line 5. Both lines are below
	// the two visible lines, and since the anchor is the selection end, autoScroll must scroll the selection start
	// (line 5) into view, not the selection end (line 8).
	f.setSelection(5*5, 8*5, 8*5)
	rect := f.ContentRect(false)
	pt := f.FromSelectionIndex(f.selectionStart)
	bottomGap := rect.Bottom() - (pt.Y + f.lineHeightAt(pt.Y))
	if bottomGap < 0 {
		bottomGap = -bottomGap
	}
	c.True(bottomGap < 1, "the start of the selection should be bottom-aligned, but is off by %v", bottomGap)
	c.True(f.FromSelectionIndex(f.selectionEnd).Y > rect.Bottom(),
		"the end of the selection should remain below the visible area")
}

// TestFieldAutoScrollLeavesCaretRoomAtEitherEnd verifies that scrolling the caret to either end of a line wider than
// the room the field has for it leaves the caret 1 px inside the text rect, whatever the alignment and however little
// the line overflows, so text scrolled back to the side it is aligned to is not scrolled at all, and that bringing
// either end into view for an assistive technology leaves the same room and never scrolls past the text.
func TestFieldAutoScrollLeavesCaretRoomAtEitherEnd(t *testing.T) {
	for _, tc := range []struct {
		name     string
		overflow float32
		hAlign   align.Enum
	}{
		{name: "start", overflow: 100, hAlign: align.Start},
		{name: "middle", overflow: 100, hAlign: align.Middle},
		{name: "end", overflow: 100, hAlign: align.End},
		{name: "start, overflowing by half a pixel", overflow: 0.5, hAlign: align.Start},
		{name: "end, overflowing by half a pixel", overflow: 0.5, hAlign: align.End},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			f := NewField()
			f.HAlign = tc.hAlign
			text := strings.Repeat("a", 50)
			// The text rect is 2 px wider than the text when it fits, leaving 1 px for the caret on each side.
			width := NewText(text, &TextDecoration{Font: f.Font}).Width() + 2 - tc.overflow
			f.SetFrameRect(geom.NewRect(0, 0, width+f.Border().Insets().Width(), 30))
			f.SetText(text)
			rect := f.textRect()
			nearlyEqual(c, rect.Right()-1, f.FromSelectionIndex(len(f.runes)).X)
			f.SetSelectionToStart()
			nearlyEqual(c, rect.X+1, f.FromSelectionIndex(0).X)
			if tc.hAlign == align.Start {
				c.Equal(float32(0), f.ScrollOffset().X, "the start of the line should not be scrolled")
			}
			f.SetSelectionToEnd()
			nearlyEqual(c, rect.Right()-1, f.FromSelectionIndex(len(f.runes)).X)
			if tc.hAlign == align.End {
				c.Equal(float32(0), f.ScrollOffset().X, "the end of the line should not be scrolled")
			}
			reveal := func(index int) {
				from, to := f.FromSelectionIndex(index), f.FromSelectionIndex(index+1)
				f.axScrollRectIntoView(geom.NewRect(from.X, from.Y, to.X-from.X, f.Font.LineHeight()))
			}
			reveal(0)
			nearlyEqual(c, rect.X+1, f.FromSelectionIndex(0).X)
			reveal(len(f.runes) - 1)
			nearlyEqual(c, rect.Right()-1, f.FromSelectionIndex(len(f.runes)).X)
			// The caret's own rect reaches 1 px past the end of the text, which must not scroll the text past its end.
			end := f.FromSelectionIndex(len(f.runes))
			caret := f.axScrollRectIntoView(geom.NewRect(end.X, end.Y, 1, f.Font.LineHeight()))
			nearlyEqual(c, rect.Right()-1, caret.X)
		})
	}
}

// TestFieldAutoScrollStaysWithinTheText verifies that autoScroll keeps the caret in view without leaving blank space
// past an end of the text while text is hidden past the other end, and leaves text that fits unscrolled, as edits
// shrink or grow the text and the caret moves between lines of different widths.
func TestFieldAutoScrollStaysWithinTheText(t *testing.T) {
	long := strings.Repeat("a", 50)
	backspace := func(f *Field) { f.Delete() }
	draw := func(f *Field) {
		frame := f.FrameRect()
		cnv, _ := newPixmapCanvas(int32(frame.Width)+1, int32(frame.Height)+1)
		f.DefaultDraw(cnv, f.ContentRect(true))
	}
	// resize gives the field room for the given number of the runes in long and of lines, then draws it.
	resize := func(runes, lines float32) func(f *Field) {
		return func(f *Field) {
			insets := f.Border().Insets()
			width := runes*NewText("a", &TextDecoration{Font: f.Font}).Width() + 2.5
			f.SetFrameRect(geom.NewRect(0, 0, width+insets.Width(), lines*f.Font.LineHeight()+insets.Height()))
			draw(f)
		}
	}
	for _, tc := range []struct {
		prepare   func(f *Field)
		check     func(c check.Checker, f *Field, leftEdge float32)
		name      string
		text      string
		steps     []func(f *Field)
		hAlign    align.Enum
		multiLine bool
	}{
		{
			name:  "backspacing at the end of start-aligned text",
			text:  long,
			steps: slices.Repeat([]func(f *Field){backspace}, 45),
		},
		{
			name:   "backspacing at the end of middle-aligned text",
			text:   long,
			hAlign: align.Middle,
			steps:  slices.Repeat([]func(f *Field){backspace}, 45),
		},
		{
			name:    "deleting from the start of end-aligned text",
			text:    long,
			hAlign:  align.End,
			prepare: func(f *Field) { f.SetSelectionToStart() },
			steps: slices.Repeat([]func(f *Field){func(f *Field) {
				f.SetSelection(0, 1)
				f.Delete()
			}}, 45),
		},
		{
			name:  "typing spaces at the end of start-aligned text",
			text:  long,
			steps: slices.Repeat([]func(f *Field){func(f *Field) { f.DefaultRuneTyped(' ') }}, 5),
		},
		{
			name:    "forward-deleting near the end of start-aligned text",
			text:    long,
			prepare: func(f *Field) { f.SetSelectionTo(len(long) - 10) },
			steps:   slices.Repeat([]func(f *Field){func(f *Field) { f.DefaultKeyDown(KeyDelete, 0, false) }}, 10),
		},
		{
			// The caret stays at the end, since the new text has as many runes.
			name:  "setting narrower text at the end of start-aligned text",
			text:  strings.Repeat("m", len(long)),
			steps: []func(f *Field){func(f *Field) { f.SetText(long) }},
		},
		{
			// As undo does, with a state whose selection is the one the field already has.
			name: "applying a state with narrower text at the end of start-aligned text",
			text: strings.Repeat("m", len(long)),
			steps: []func(f *Field){func(f *Field) {
				end := len(long)
				f.ApplyFieldState(&FieldState{Text: long, SelectionStart: end, SelectionEnd: end, SelectionAnchor: end})
			}},
		},
		{
			// The replacement has as many runes, so the caret stays at the end.
			name:  "replacing with narrower text at the end of start-aligned text",
			text:  strings.Repeat("m", len(long)),
			steps: []func(f *Field){func(f *Field) { f.replaceRunes(0, len(f.runes), long) }},
		},
		{
			name:      "moving between lines narrower than the widest",
			text:      "ab\n" + long + "\nab",
			multiLine: true,
			steps: []func(f *Field){
				func(f *Field) { f.SetSelectionTo(3 + len(long)) },
				func(f *Field) { f.SetSelectionToEnd() },
			},
			// The caret came from the end of the widest line, so it is revealed at the left edge, not at offset 0.
			check: func(c check.Checker, f *Field, leftEdge float32) {
				nearlyEqual(c, leftEdge, f.FromSelectionIndex(len(f.runes)).X)
			},
		},
		{
			name:  "widening start-aligned text until it fits",
			text:  long,
			steps: []func(f *Field){resize(35, 4), resize(60, 4)},
		},
		{
			name:      "heightening lines until they fit",
			text:      strings.Repeat("line\n", 7) + "line",
			multiLine: true,
			steps:     []func(f *Field){resize(20, 6), resize(20, 10)},
		},
		{
			name:      "typing in a line taller than the text rect",
			text:      "ab",
			multiLine: true,
			prepare:   func(f *Field) { resize(20, 1-5/f.Font.LineHeight())(f) },
			steps:     slices.Repeat([]func(f *Field){func(f *Field) { f.DefaultRuneTyped('a') }}, 2),
		},
		{
			name:      "extending a selection back in a line taller than the text rect",
			text:      "abcd",
			multiLine: true,
			prepare:   func(f *Field) { resize(20, 1-5/f.Font.LineHeight())(f) },
			steps:     slices.Repeat([]func(f *Field){func(f *Field) { f.handleArrowLeft(true, false) }}, 2),
		},
		{
			name: "shrinking the font of start-aligned text",
			text: long,
			steps: []func(f *Field){func(f *Field) {
				f.Font = f.Font.Face().Font(f.Font.Size() / 2)
				draw(f)
			}},
		},
		{
			name: "obscuring start-aligned text with a narrower rune",
			text: strings.Repeat("W", 50),
			steps: []func(f *Field){func(f *Field) {
				f.ObscurementRune = '.'
				draw(f)
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			var f *Field
			if tc.multiLine {
				f = NewMultiLineField()
				f.SetWrap(false)
			} else {
				f = NewField()
			}
			f.HAlign = tc.hAlign
			insets := f.Border().Insets()
			// Room for 20 of the runes and the caret, with half a pixel to spare.
			width := 20*NewText("a", &TextDecoration{Font: f.Font}).Width() + 2.5
			f.SetFrameRect(geom.NewRect(0, 0, width+insets.Width(), 4*f.Font.LineHeight()+insets.Height()))
			f.SetText(tc.text)
			if tc.prepare != nil {
				tc.prepare(f)
			}
			for i := -1; i < len(tc.steps); i++ {
				if i >= 0 {
					tc.steps[i](f)
				}
				rect := f.textRect()
				leftEdge, rightEdge := rect.X+1, rect.Right()-1
				caret := f.FromSelectionIndex(f.selectionEnd)
				inView := caret.X >= leftEdge-0.001 && caret.X <= rightEdge+0.001
				c.True(inView, "after step %d, the caret at %v should be in view", i, caret.X)
				minX := float32(math.MaxFloat32)
				maxX := -minX
				start := 0
				for line := range strings.SplitSeq(f.Text(), "\n") {
					n := len([]rune(line))
					minX = min(minX, f.FromSelectionIndex(start).X)
					maxX = max(maxX, f.FromSelectionIndex(start+n).X)
					start += n + 1
				}
				var fitted bool
				if maxX-minX > rightEdge-leftEdge {
					fitted = minX <= leftEdge+0.001 && maxX >= rightEdge-0.001
					c.True(fitted, "after step %d, the text from %v to %v should reach both edges", i, minX, maxX)
				} else {
					fitted = f.ScrollOffset().X == 0
					c.True(fitted, "after step %d, text that fits should not be scrolled by %v", i, f.ScrollOffset().X)
				}
				if tc.multiLine {
					// Every line is as tall as its font's line height, and one taller than the rect shows its top.
					lineHeight := f.Font.LineHeight()
					inView = inView && caret.Y >= rect.Y-0.001 && caret.Y+min(lineHeight, rect.Height) <= rect.Bottom()+0.001
					c.True(inView, "after step %d, the caret's line at %v should be in view", i, caret.Y)
					top := f.FromSelectionIndex(0).Y
					bottom := f.FromSelectionIndex(len(f.runes)).Y + lineHeight
					if bottom-top > rect.Height {
						fitted = fitted && top <= rect.Y+0.001 && bottom >= rect.Bottom()-0.001
						c.True(fitted, "after step %d, the lines from %v to %v should reach the top and bottom", i, top,
							bottom)
					} else {
						fitted = fitted && f.ScrollOffset().Y == 0
						c.True(fitted, "after step %d, lines that fit should not be scrolled by %v", i, f.ScrollOffset().Y)
					}
				}
				if !inView || !fitted {
					break
				}
			}
			if tc.check != nil {
				tc.check(c, f, f.textRect().X+1)
			}
		})
	}
}

// TestFieldDrawDoesNotRevealTheCaret verifies that drawing leaves a scroll offset that is in range where it is, even
// with the caret out of view: only moving the selection or changing the text scrolls to the caret.
func TestFieldDrawDoesNotRevealTheCaret(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetFrameRect(geom.NewRect(0, 0, 100, 30))
	f.SetText(strings.Repeat("a", 50))
	f.SetScrollOffset(geom.Point{})
	c.True(f.FromSelectionIndex(len(f.runes)).X > f.textRect().Right(), "the caret at the end should be out of view")
	cnv, _ := newPixmapCanvas(101, 31)
	f.DefaultDraw(cnv, f.ContentRect(true))
	c.Equal(geom.Point{}, f.ScrollOffset(), "drawing should not have scrolled to the caret")
}

// wrapTestField returns a single-line field with wrap enabled whose text soft-wraps into exactly two lines, plus the
// rune index of the soft-wrap boundary (the first rune of the second visual line).
func wrapTestField(c check.Checker) (f *Field, boundary int) {
	f = NewField()
	f.SetWrap(true)
	f.SetText("aaaa aaaa")
	var insets geom.Insets
	if b := f.Border(); b != nil {
		insets = b.Insets()
	}
	// Choose a wrap width that fits the first word plus its trailing space, but not the whole text, so the field
	// breaks into two soft-wrapped lines. prepareLines uses ContentRect(false).Width - 2 as the wrap width.
	full := NewText("aaaa aaaa", &TextDecoration{Font: f.Font}).Width()
	f.SetFrameRect(geom.NewRect(0, 0, full*0.7+2+insets.Width(), 4*f.Font.LineHeight()+insets.Height()))
	f.prepareLinesForCurrentWidth()
	c.Equal(2, len(f.lines), "the text should soft-wrap into exactly two lines")
	return f, len(f.lines[0].Runes())
}

// TestFieldWrapSingleLineFromSelectionIndex verifies that FromSelectionIndex maps rune indexes past the first visual
// line of a wrap-enabled single-line field onto the correct wrapped line. It used to short-circuit on !multiLine and
// place every index on line 0, breaking the caret position, ScrollSelectionIntoView, and autoScroll.
func TestFieldWrapSingleLineFromSelectionIndex(t *testing.T) {
	c := check.New(t)
	f, boundary := wrapTestField(c)
	rect := f.ContentRect(false)
	line0Height := max(f.lines[0].Height(), f.Font.LineHeight())

	// An index on the first line stays on the first line.
	nearlyEqual(c, rect.Y, f.FromSelectionIndex(0).Y)

	// The soft-wrap boundary maps to the start of the second visual line, matching where DefaultDraw puts the caret.
	pt := f.FromSelectionIndex(boundary)
	nearlyEqual(c, rect.Y+line0Height, pt.Y)
	nearlyEqual(c, f.textLeft(f.lines[1], rect), pt.X)

	// The end of the text maps to the end of the second visual line, not the fallback zero-width position.
	pt = f.FromSelectionIndex(len(f.runes))
	nearlyEqual(c, rect.Y+line0Height, pt.Y)
	nearlyEqual(c, f.textLeft(f.lines[1], rect)+f.lines[1].Width(), pt.X)
}

// TestFieldWrapSingleLineDrawsSingleCaret verifies that a caret sitting on a soft-wrap boundary of a wrap-enabled
// single-line field is drawn exactly once, at the start of the second visual line. The cursor-draw condition used to be
// satisfied on both sides of the boundary, drawing a second caret at the end of the first line.
func TestFieldWrapSingleLineDrawsSingleCaret(t *testing.T) {
	c := check.New(t)
	swapRedrawSet(t)
	w := newRedrawTestWindow()
	f, boundary := wrapTestField(c)
	w.root.AddChild(f)
	w.focused = true
	w.focus = f.AsPanel()
	f.setSelection(boundary, boundary, boundary)
	f.showCursor = true
	f.pending = true            // Keep scheduleBlink from queuing a blink task in this headless test.
	f.EditableInk = Transparent // Keep the background fill out of the pixmap so only text and caret ink remain.

	frame := f.FrameRect()
	cnv, pix := newPixmapCanvas(int32(frame.Width)+1, int32(frame.Height)+1)
	f.DefaultDraw(cnv, f.ContentRect(true))

	rect := f.ContentRect(false)
	line0Height := max(f.lines[0].Height(), f.Font.LineHeight())
	line0Top := int32(rect.Y + 1)
	line0Bottom := int32(rect.Y + line0Height - 1)
	rowAt := func(y int32) []uint32 {
		return pix.Pix[int(y)*int(pix.RowPixels) : int(y)*int(pix.RowPixels)+int(pix.Width)]
	}

	// Nothing may be drawn to the right of the first line's glyphs: the phantom caret used to appear there, one space
	// width past the last glyph. The trailing space is excluded from the width so the scan covers the caret location.
	glyphEnd := f.textLeft(f.lines[0], rect) + NewTextFromRunes(f.runes[:boundary-1], &TextDecoration{Font: f.Font}).Width()
	for y := line0Top; y <= line0Bottom; y++ {
		row := rowAt(y)
		for x := int32(glyphEnd + 2); x < pix.Width; x++ {
			c.Equal(uint32(0), row[x]>>24, "no caret may be drawn on the first line past its glyphs (row %d, col %d)", y, x)
		}
	}

	// The caret must be drawn at the start of the second visual line.
	line1Top := line0Bottom + 2
	line1Bottom := int32(rect.Y + line0Height + max(f.lines[1].Height(), f.Font.LineHeight()) - 1)
	caretX := int32(f.textLeft(f.lines[1], rect))
	found := false
	for y := line1Top; y <= line1Bottom && !found; y++ {
		row := rowAt(y)
		for x := max(caretX-2, 0); x <= caretX+2 && x < pix.Width; x++ {
			if row[x]>>24 != 0 {
				found = true
				break
			}
		}
	}
	c.True(found, "the caret should be drawn at the start of the second visual line")
}

// TestFieldApplyFieldStateRedrawsWhenOnlyTextChanges verifies that ApplyFieldState marks the field for redraw when the
// text changes but the selection is identical, as happens when undoing a forward-delete: the deletion removes the rune
// at the caret without moving it, so undo restores different text with the same selection triple.
func TestFieldApplyFieldStateRedrawsWhenOnlyTextChanges(t *testing.T) {
	c := check.New(t)
	w := newRedrawTestWindow()
	swapRedrawSet(t)
	f := NewField()
	w.root.AddChild(f)
	f.SetText("ab") // Leaves the caret at the end: selection (2, 2), anchor 2.
	redrawSet = make(map[*Window]struct{})
	f.ApplyFieldState(&FieldState{Text: "abX", SelectionStart: 2, SelectionEnd: 2, SelectionAnchor: 2})
	c.Equal("abX", f.Text())
	_, pending := redrawSet[w]
	c.True(pending, "restoring text without changing the selection must still mark the field for redraw")
}

// TestFieldSetWrapInvalidatesLineCache verifies that toggling SetWrap rebuilds the cached lines even when the field's
// content width is unchanged. SetWrap used to only mark for layout/redraw without resetting linesBuiltFor, so a later
// prepareLines call at the same width silently reused lines built with the old wrap setting and the toggle had no
// visible effect.
func TestFieldSetWrapInvalidatesLineCache(t *testing.T) {
	c := check.New(t)
	f, _ := wrapTestField(c) // Wrap is enabled and the text soft-wraps into exactly two lines.
	f.SetWrap(false)
	f.prepareLinesForCurrentWidth()
	c.Equal(1, len(f.lines), "disabling wrap at the same width must rebuild the lines unwrapped")
	f.SetWrap(true)
	f.prepareLinesForCurrentWidth()
	c.Equal(2, len(f.lines), "re-enabling wrap at the same width must rebuild the soft-wrapped lines")
}

// TestFieldObscurementRuneChangeInvalidatesLineCache verifies that changing the public ObscurementRune field (e.g. a
// "show password" toggle) rebuilds the cached lines even when the field's content width is unchanged.
func TestFieldObscurementRuneChangeInvalidatesLineCache(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetText("secret")
	f.SetFrameRect(geom.NewRect(0, 0, 200, 40))
	f.prepareLinesForCurrentWidth()
	c.Equal(1, len(f.lines))
	c.Equal("secret", f.lines[0].String())
	f.ObscurementRune = '•'
	f.prepareLinesForCurrentWidth()
	c.Equal("••••••", f.lines[0].String(), "setting ObscurementRune must rebuild the lines obscured")
	f.ObscurementRune = 0
	f.prepareLinesForCurrentWidth()
	c.Equal("secret", f.lines[0].String(), "clearing ObscurementRune must rebuild the lines unobscured")
}

// TestFieldFontChangeInvalidatesLineCache verifies that changing the public Font field rebuilds the cached lines even
// when the field's content width is unchanged.
func TestFieldFontChangeInvalidatesLineCache(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetText("hello")
	f.SetFrameRect(geom.NewRect(0, 0, 200, 80))
	f.prepareLinesForCurrentWidth()
	oldWidth := f.lines[0].Width()
	f.Font = f.Font.Face().Font(f.Font.Size() * 2)
	f.prepareLinesForCurrentWidth()
	c.True(f.lines[0].Width() > oldWidth,
		"doubling the font size must rebuild the lines with the new font (old width %v, new width %v)",
		oldWidth, f.lines[0].Width())
}

// multiLineSelectionTestField returns a multi-line field holding five identical 4-rune lines, tall and wide enough to
// show them all without wrapping, so rune index i*5 is the first rune of line i.
func multiLineSelectionTestField() *Field {
	f := NewMultiLineField()
	f.SetText("line\nline\nline\nline\nline")
	var insets geom.Insets
	if b := f.Border(); b != nil {
		insets = b.Insets()
	}
	f.SetFrameRect(geom.NewRect(0, 0, 200+insets.Width(), 5*f.Font.LineHeight()+insets.Height()))
	return f
}

// TestFieldShiftClickKeepsAnchor verifies that a shift-click extends the selection from the existing anchor and leaves
// that anchor in place. The click position used to become the new anchor, so the gesture's fixed end moved to the click
// point and a following drag or second shift-click extended from the wrong end, visibly dropping the previously
// selected range mid-gesture.
func TestFieldShiftClickKeepsAnchor(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetText("hello world")
	f.SetFrameRect(geom.NewRect(0, 0, 400, 100))
	c.Equal(8, f.ToSelectionIndex(f.FromSelectionIndex(8)), "rune positions must round trip for this test to mean anything")

	// Put the caret, and therefore the anchor, at index 2.
	f.setSelection(2, 2, 2)

	// A shift-click extends from the anchor at 2 without moving it.
	f.DefaultMouseDown(f.FromSelectionIndex(8), ButtonLeft, 1, mod.Shift)
	c.Equal(2, f.selectionStart)
	c.Equal(8, f.selectionEnd)
	c.Equal(2, f.selectionAnchor)

	// A second shift-click still extends from that same fixed end rather than from the first click point.
	f.DefaultMouseDown(f.FromSelectionIndex(5), ButtonLeft, 1, mod.Shift)
	c.Equal(2, f.selectionStart)
	c.Equal(5, f.selectionEnd)
	c.Equal(2, f.selectionAnchor)

	// A shift-click before the anchor flips the selection to the other side of it, again keeping the anchor put.
	f.DefaultMouseDown(f.FromSelectionIndex(0), ButtonLeft, 1, mod.Shift)
	c.Equal(0, f.selectionStart)
	c.Equal(2, f.selectionEnd)
	c.Equal(2, f.selectionAnchor)

	// A drag after the shift-click continues from the anchor, not from the last click point.
	f.DefaultMouseDrag(f.FromSelectionIndex(9), ButtonLeft, 0)
	c.Equal(2, f.selectionStart)
	c.Equal(9, f.selectionEnd)

	// An unshifted click still moves the anchor to the click position and collapses the selection there.
	f.DefaultMouseDown(f.FromSelectionIndex(4), ButtonLeft, 1, mod.None)
	c.Equal(4, f.selectionStart)
	c.Equal(4, f.selectionEnd)
	c.Equal(4, f.selectionAnchor)
}

// TestFieldShiftArrowCrossingAnchorFlipsSelection verifies that a shift+up/down move whose free end crosses the anchor
// flips the selection past it. Such a move used to hand setSelection an end below its start, which collapsed the
// selection to an empty caret and silently destroyed it.
func TestFieldShiftArrowCrossingAnchorFlipsSelection(t *testing.T) {
	c := check.New(t)

	// Shift+right then shift+up: the free end starts after the anchor and lands a line above it.
	f := multiLineSelectionTestField()
	f.setSelection(12, 13, 12)
	f.handleArrowUp(true, false)
	c.Equal(8, f.selectionStart)
	c.Equal(12, f.selectionEnd)
	c.Equal(12, f.selectionAnchor)
	c.True(f.HasSelectionRange())

	// The same crossing by word must flip too, rather than collapsing at the anchor.
	f = multiLineSelectionTestField()
	f.setSelection(12, 13, 12)
	f.handleArrowUp(true, true)
	c.Equal(12, f.selectionEnd)
	c.Equal(12, f.selectionAnchor)
	c.True(f.selectionStart < 12)
	c.True(f.HasSelectionRange())

	// Shift+left then shift+down: the mirror case, where the free end starts before the anchor and lands a line below.
	f = multiLineSelectionTestField()
	f.setSelection(11, 12, 12)
	f.handleArrowDown(true, false)
	c.Equal(12, f.selectionStart)
	c.Equal(16, f.selectionEnd)
	c.Equal(12, f.selectionAnchor)
	c.True(f.HasSelectionRange())

	f = multiLineSelectionTestField()
	f.setSelection(11, 12, 12)
	f.handleArrowDown(true, true)
	c.Equal(12, f.selectionStart)
	c.Equal(12, f.selectionAnchor)
	c.True(f.selectionEnd > 12)
	c.True(f.HasSelectionRange())
}

// TestFieldShiftArrowWithoutCrossingAnchorIsUnchanged verifies that the flip handling leaves the ordinary,
// non-crossing shift+up/down extensions alone.
func TestFieldShiftArrowWithoutCrossingAnchorIsUnchanged(t *testing.T) {
	c := check.New(t)

	// Extending downward from an anchor that stays the selection start.
	f := multiLineSelectionTestField()
	f.setSelection(7, 12, 7)
	f.handleArrowDown(true, false)
	c.Equal(7, f.selectionStart)
	c.Equal(17, f.selectionEnd)
	c.Equal(7, f.selectionAnchor)

	// Extending upward from an anchor that stays the selection end.
	f = multiLineSelectionTestField()
	f.setSelection(7, 12, 12)
	f.handleArrowUp(true, false)
	c.Equal(2, f.selectionStart)
	c.Equal(12, f.selectionEnd)
	c.Equal(12, f.selectionAnchor)
}

// TestFieldAXTextLinesAdvancesMatchThePositionFormula verifies that the rune boundaries axTextLines hands an assistive
// technology are exactly the ones Text.PositionForRuneIndex gives for each of them. They are accumulated over the
// line's widths rather than summed from the start of the line once per boundary, which is what keeps the cost linear in
// the line's length rather than quadratic in it, and this runs on every published description of the focused field. A
// running sum that drifted from the formula would move every character of the line a screen reader draws its cursor
// around, so the two have to agree to the bit.
func TestFieldAXTextLinesAdvancesMatchThePositionFormula(t *testing.T) {
	c := check.New(t)

	// A text area, whose lines are broken by the line feeds in the content. The last of them owns the line feed ending
	// it, so it has one boundary more than it has runes laid out, which is where the formula clamps to the full width
	// of the line.
	f := NewMultiLineField()
	f.SetText("a long enough line to measure something with\nshort\n")
	f.SetFrameRect(geom.NewRect(0, 0, 400, 8*f.Font.LineHeight()))
	axCheckAdvancesAgainstFormula(c, f)

	// A single-line field that wraps, whose lines are broken to the field's width instead.
	wrapped, _ := wrapTestField(c)
	axCheckAdvancesAgainstFormula(c, wrapped)
}

// axCheckAdvancesAgainstFormula compares every boundary axTextLines reports against Text.PositionForRuneIndex, which is
// what it was written with before the running sum replaced it.
func axCheckAdvancesAgainstFormula(c check.Checker, f *Field) {
	c.Helper()
	lines := f.axTextLines()
	c.Equal(len(f.lines), len(lines), "there is one reported line per laid-out line")
	for i, line := range lines {
		c.Equal((line.End-line.Start)+1, len(line.Advances),
			"line %d holds one offset per rune, plus the end of the last one", i)
		for j := range line.Advances {
			c.Equal(f.lines[i].PositionForRuneIndex(j), line.Advances[j], "line %d, boundary %d", i, j)
		}
	}
}

// TestFieldBlinkClearsPendingWhenDetached verifies that a blink task firing while the field is not in a valid window
// still clears the pending flag. Leaving it set would permanently suppress caret blinking after the field is
// re-attached to a window, since scheduleBlink refuses to schedule while pending is true.
func TestFieldBlinkClearsPendingWhenDetached(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.pending = true
	f.blink()
	c.False(f.pending)
}

// TestFieldDefaultKeyDownConsumesOSMenuCommandKeys verifies that DefaultKeyDown reports OS-menu-command key
// combinations it acted upon as handled, so that dispatch stops rather than continuing to ancestors (e.g. a Table,
// which treats arrow keys as navigation without checking the command modifier).
func TestFieldDefaultKeyDownConsumesOSMenuCommandKeys(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetText("hello")
	cmd := mod.OSMenuCommand()
	for _, keyCode := range []KeyCode{KeyLeft, KeyRight, KeyUp, KeyDown} {
		c.True(f.DefaultKeyDown(keyCode, cmd, false), "cmd+%v must be reported as handled", keyCode)
	}
	c.True(f.CanSelectAll())
	c.True(f.DefaultKeyDown(KeyA, cmd, false), "cmd+A must be reported as handled when select-all is possible")
	c.False(f.CanSelectAll())
	c.False(f.DefaultKeyDown(KeyA, cmd, false),
		"cmd+A must not be reported as handled when everything is already selected")
	c.False(f.DefaultKeyDown(KeyB, cmd, false), "an unbound command key must not be reported as handled")
}

// TestFieldDefaultDrawWashesInvalidFieldWithErrorInk verifies that an invalid field keeps its normal background with a
// light wash of the error ink laid over it, and that the wash goes away once the field is valid again.
func TestFieldDefaultDrawWashesInvalidFieldWithErrorInk(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetFrameRect(geom.NewRect(0, 0, 60, 30))
	f.EditableInk = White
	centerPixel := func() uint32 {
		cnv, pix := newPixmapCanvas(61, 31)
		f.DefaultDraw(cnv, f.ContentRect(true))
		center := f.ContentRect(false).Center()
		return pix.Pix[int(center.Y)*int(pix.RowPixels)+int(center.X)]
	}

	f.ValidateCallback = func() bool { return false }
	f.Validate()
	c.True(f.Invalid())
	px := centerPixel()
	red := px & 0xFF
	green := (px >> 8) & 0xFF
	c.Equal(uint32(0xFF), px>>24, "the washed background should be opaque")
	c.NotEqual(uint32(0xFFFFFFFF), px, "the background should be washed with the error ink")
	c.True(red > 133 && red < 255, "the wash should be light, not the full error ink: red is %d", red)
	c.True(red > green, "the wash should tint the background red: red %d, green %d", red, green)

	f.ValidateCallback = nil
	f.Validate()
	c.False(f.Invalid())
	c.Equal(uint32(0xFFFFFFFF), centerPixel(), "a valid field should show its plain background")
}

// TestFieldDrawsDisabledWatermarkGrayAt30Percent verifies that a disabled field grays its watermark, as it does its
// text, and draws it at the 30% opacity an enabled field draws it at.
func TestFieldDrawsDisabledWatermarkGrayAt30Percent(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.Watermark = "Watermark"
	f.SetEnabled(false)
	f.BackgroundInk = Transparent
	f.OnBackgroundInk = Red
	f.SetFrameRect(geom.NewRect(0, 0, 200, 30))
	cnv, pix := newPixmapCanvas(201, 31)
	f.DefaultDraw(cnv, f.ContentRect(true))
	var strongest, spread, worst uint32
	for _, px := range pix.Pix {
		strongest = max(strongest, px>>24)
		if px>>24 != 0 {
			r, g, b := px&0xFF, (px>>8)&0xFF, (px>>16)&0xFF
			if s := max(r, g, b) - min(r, g, b); s > spread {
				spread, worst = s, px
			}
		}
	}
	c.True(strongest >= 74 && strongest <= 80,
		"the watermark should be drawn at 30%% opacity, but its strongest pixel has an alpha of %d", strongest)
	c.True(spread <= 2, "the watermark should be gray, but has the pixel 0x%08X", worst)
}

// TestInstallAccessoryPanelBorderIsErrorAware verifies that the borders InstallAccessoryPanel installs draw their line
// with an ink that follows the field's validity, in both focus states.
func TestInstallAccessoryPanelBorderIsErrorAware(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.InstallAccessoryPanel(NewLabel())
	for _, focused := range []bool{false, true, false} {
		if focused {
			f.GainedFocusCallback()
		} else {
			f.LostFocusCallback()
		}
		_, ok := f.Border().(*accessoryBorder)
		c.True(ok, "the border should be an accessoryBorder (focused: %v)", focused)
		ink, ok := lineInkOf(f.Border()).(*fieldBorderInk)
		c.True(ok, "the wrapped line ink should be error-aware (focused: %v)", focused)
		if ok {
			c.True(ink.field == f, "the line ink should follow this field (focused: %v)", focused)
		}
	}
}

// TestFieldKeyDownSkipsHiddenSuggestions verifies that a field hands its keys to its suggestions only while they are
// showing.
func TestFieldKeyDownSkipsHiddenSuggestions(t *testing.T) {
	c := check.New(t)
	f := NewField()
	f.SetText("abc")
	f.SetSelectionTo(0)
	host := &fakeSuggestionsHost{}
	f.suggestions = host
	c.True(f.DefaultKeyDown(KeyEnd, 0, false))
	c.Equal(0, len(host.keys), "not handed to suggestions that are not showing")
	start, _ := f.Selection()
	c.Equal(3, start, "the field handled it")
	f.SetSelectionTo(0)
	host.shown = true
	c.True(f.DefaultKeyDown(KeyEnd, 0, false))
	c.Equal([]KeyCode{KeyEnd}, host.keys)
	start, _ = f.Selection()
	c.Equal(0, start, "the suggestions consumed it")
}

// lineNumberTestField returns a field in the monospaced font that numbers its lines and holds text, with a content
// area as wide as width and as tall as the given number of rows.
func lineNumberTestField(text string, wrap bool, width float32, rows int) *Field {
	f := NewMultiLineField()
	f.Font = MonospacedFont
	f.SetWrap(wrap)
	f.SetText(text)
	f.SetShowLineNumbers(true)
	var insets geom.Insets
	if b := f.Border(); b != nil {
		insets = b.Insets()
	}
	f.SetFrameRect(geom.NewRect(0, 0, width+insets.Width(), float32(rows)*f.Font.LineHeight()+insets.Height()))
	return f
}

// TestFieldTextAreaExcludesLineNumberGutter verifies that the text of a field that numbers its lines is laid out, hit,
// scrolled and described to the right of the gutter, and that the gutter's width is part of the field's size.
func TestFieldTextAreaExcludesLineNumberGutter(t *testing.T) {
	longLine := strings.Repeat("a", 100)
	words := strings.Repeat("ab ", 55) + "ab"
	for _, tc := range []struct {
		check func(c check.Checker, f *Field, content geom.Rect, gutter float32)
		name  string
		text  string
		wrap  bool
	}{
		{
			name: "wrapping width",
			text: words,
			wrap: true,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				f.prepareLinesForCurrentWidth()
				c.Equal(content.Width-gutter-2, f.linesBuiltFor, "the lines should be laid out at the text's width")
				frame := f.FrameRect()
				cnv, _ := newPixmapCanvas(int32(frame.Width)+1, int32(frame.Height)+1)
				f.DefaultDraw(cnv, f.ContentRect(true))
				c.Equal(content.Width-gutter-2, f.linesBuiltFor, "the lines should be drawn at the text's width")
			},
		},
		{
			name: "minimum width",
			text: "abc",
			wrap: true,
			check: func(c check.Checker, f *Field, _ geom.Rect, gutter float32) {
				minSize, _, _ := f.DefaultSizes(geom.Size{})
				c.Equal(f.MinimumTextWidth+2+gutter+f.Border().Insets().Width(), minSize.Width)
			},
		},
		{
			name: "preferred width",
			text: "abc\nabcdefgh",
			wrap: true,
			check: func(c check.Checker, f *Field, _ geom.Rect, gutter float32) {
				_, prefSize, _ := f.DefaultSizes(geom.Size{})
				longest := NewText("abcdefgh", &TextDecoration{Font: f.Font}).Width()
				c.Equal(xmath.Ceil(max(longest, f.MinimumTextWidth)+2+gutter+f.Border().Insets().Width()),
					prefSize.Width)
			},
		},
		{
			name: "wrap width for a width hint",
			text: words,
			wrap: true,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				text := NewText(words, &TextDecoration{Font: f.Font})
				c.NotEqual(len(text.BreakToWidth(content.Width-2)), len(text.BreakToWidth(content.Width-gutter-2)),
					"the gutter must change how the text wraps for this case to mean anything")
				f.prepareLinesForCurrentWidth()
				_, prefSize, _ := f.DefaultSizes(geom.NewSize(f.FrameRect().Width, 0))
				var height float32
				for _, line := range f.lines {
					height += line.Extents().Height
				}
				c.Equal(xmath.Ceil(height+f.Border().Insets().Height()), prefSize.Height,
					"the preferred height should be that of the rows the field draws at that width")
			},
		},
		{
			name: "caret position",
			text: "abc",
			wrap: true,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				pt := f.FromSelectionIndex(0)
				nearlyEqual(c, content.X+gutter+1, pt.X)
				nearlyEqual(c, content.Y, pt.Y)
			},
		},
		{
			name: "hit test",
			text: "abcdefgh",
			wrap: true,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				advance := f.Font.SimpleWidth("a")
				where := geom.NewPoint(content.X+gutter+1+2*advance+advance/4, content.Y+f.Font.LineHeight()/2)
				c.Equal(2, f.ToSelectionIndex(where))
			},
		},
		{
			name: "accessibility line bounds",
			text: "abc",
			wrap: true,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				lines := f.axTextLines()
				c.Equal(1, len(lines))
				nearlyEqual(c, content.X+gutter+1, lines[0].Bounds.X)
			},
		},
		{
			name: "autoscroll keeps the caret out of the gutter",
			text: longLine,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				f.SetSelectionToStart()
				f.SetSelectionToEnd()
				c.True(f.ScrollOffset().X < 0, "the end of the line should have been scrolled into view")
				// The last caret position the scrolling has left behind the gutter.
				pos := len(f.runes)
				for pos > 0 && f.FromSelectionIndex(pos).X >= content.X+gutter {
					pos--
				}
				c.True(f.FromSelectionIndex(pos).X >= content.X, "the caret should start out behind the gutter")
				f.SetSelectionTo(pos)
				x := f.FromSelectionIndex(pos).X
				c.True(x >= content.X+gutter, "the caret at %v should have been scrolled out from behind the gutter", x)
			},
		},
		{
			name: "accessibility scrolling keeps the range out of the gutter",
			text: longLine,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				f.SetSelectionToStart()
				f.SetSelectionToEnd()
				rect := f.axScrollRectIntoView(geom.NewRect(content.X+1, content.Y, f.Font.SimpleWidth("a"),
					f.Font.LineHeight()))
				nearlyEqual(c, content.X+gutter+1, rect.X)
			},
		},
		{
			name: "a press in the gutter lands at the start of the row",
			text: longLine + "\n" + longLine,
			check: func(c check.Checker, f *Field, content geom.Rect, _ float32) {
				f.SetSelectionToStart()
				f.SetSelectionToEnd()
				c.True(f.ScrollOffset().X < 0, "the end of the line should have been scrolled into view")
				f.DefaultMouseDown(geom.NewPoint(content.X+1, content.Y+f.Font.LineHeight()*1.5), ButtonLeft, 1,
					mod.None)
				c.Equal(len(longLine)+1, f.selectionStart)
				c.Equal(len(longLine)+1, f.selectionEnd)
			},
		},
		{
			name: "up and down keep the column of a caret scrolled behind the gutter",
			text: longLine + "\n" + longLine,
			check: func(c check.Checker, f *Field, content geom.Rect, gutter float32) {
				next := len(longLine) + 1
				f.SetSelectionTo(10)
				f.axScrollRangeIntoView(95, 100)
				c.True(f.FromSelectionIndex(10).X < content.X+gutter, "the caret should be behind the gutter")
				f.DefaultKeyDown(KeyDown, 0, false)
				c.Equal(next+10, f.selectionEnd)
				f.axScrollRangeIntoView(next+95, next+100)
				c.True(f.FromSelectionIndex(next+10).X < content.X+gutter, "the caret should be behind the gutter")
				f.DefaultKeyDown(KeyUp, 0, false)
				c.Equal(10, f.selectionEnd)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			f := lineNumberTestField(tc.text, tc.wrap, 200, 3)
			_, gutter := f.lineNumberGutter()
			c.True(gutter > 0, "the field should have a gutter")
			tc.check(c, f, f.ContentRect(false), gutter)
		})
	}
}

// TestFieldLineNumberGutterWidth verifies that the gutter has room for at least two digits, and that it widens as the
// line count gains a digit and as the font grows.
func TestFieldLineNumberGutterWidth(t *testing.T) {
	for _, tc := range []struct {
		change func(f *Field)
		name   string
		text   string
		wider  bool
	}{
		{
			name:   "at least two digits",
			text:   "x",
			change: func(f *Field) { f.SetText(strings.Repeat("x\n", 9) + "x") },
		},
		{
			name: "an edit adds a digit",
			text: strings.Repeat("x\n", 98) + "x",
			change: func(f *Field) {
				f.SetSelectionToEnd()
				f.DefaultRuneTyped('\n')
			},
			wider: true,
		},
		{
			name:   "follows the font",
			text:   "x",
			change: func(f *Field) { f.Font = f.Font.Face().Font(f.Font.Size() * 2) },
			wider:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			f := NewMultiLineField()
			f.Font = MonospacedFont
			f.SetText(tc.text)
			f.SetShowLineNumbers(true)
			_, before := f.lineNumberGutter()
			tc.change(f)
			_, after := f.lineNumberGutter()
			if tc.wider {
				c.True(after > before, "the gutter should have widened from %v, but is %v", before, after)
			} else {
				c.Equal(before, after)
			}
		})
	}
}

// TestFieldDrawsLineNumbers verifies that the gutter shows a number beside the first row of each line and nothing
// beside the rows a wrapped line continues on, and that a selection scrolled under it is not drawn there.
func TestFieldDrawsLineNumbers(t *testing.T) {
	for _, tc := range []struct {
		prepare func(f *Field, w *Window)
		check   func(c check.Checker, f *Field, gutterAt func(row int) (ink, selection bool))
		name    string
		text    string
		wrap    bool
	}{
		{
			name: "trailing line feed",
			text: "a\n",
			wrap: true,
			check: func(c check.Checker, f *Field, gutterAt func(row int) (ink, selection bool)) {
				c.Equal(2, len(f.lines))
				for row := range 2 {
					ink, _ := gutterAt(row)
					c.True(ink, "row %d should be numbered", row)
				}
			},
		},
		{
			name: "wrapped rows unnumbered",
			text: strings.Repeat("ab ", 55) + "ab\nb",
			wrap: true,
			check: func(c check.Checker, f *Field, gutterAt func(row int) (ink, selection bool)) {
				c.True(len(f.lines) > 2, "the first line should wrap")
				for row := range f.lines {
					ink, _ := gutterAt(row)
					c.Equal(row == 0 || row == len(f.lines)-1, ink, "row %d", row)
				}
			},
		},
		{
			name: "empty field shows 1",
			wrap: true,
			check: func(c check.Checker, _ *Field, gutterAt func(row int) (ink, selection bool)) {
				ink, _ := gutterAt(0)
				c.True(ink, "the empty field should be numbered")
			},
		},
		{
			name: "scrolled selection stays out of the gutter",
			text: strings.Repeat("a", 100),
			prepare: func(f *Field, w *Window) {
				w.focused = true
				w.focus = f.AsPanel()
				f.setSelection(0, len(f.runes), 0) // The anchor at the start keeps the end in view.
			},
			check: func(c check.Checker, f *Field, gutterAt func(row int) (ink, selection bool)) {
				c.True(f.ScrollOffset().X < 0, "the end of the line should have been scrolled into view")
				ink, selection := gutterAt(0)
				c.True(ink, "the row should be numbered")
				c.False(selection, "the selection should not be drawn in the gutter")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			swapRedrawSet(t)
			w := newRedrawTestWindow()
			f := lineNumberTestField(tc.text, tc.wrap, 200, 12)
			w.root.AddChild(f)
			f.pending = true // Keep scheduleBlink from queuing a blink task in this headless test.
			f.EditableInk = Transparent
			f.OnEditableInk = Black
			f.SelectionInk = Blue
			f.OnSelectionInk = White
			if tc.prepare != nil {
				tc.prepare(f, w)
			}
			frame := f.FrameRect()
			cnv, pix := newPixmapCanvas(int32(frame.Width)+1, int32(frame.Height)+1)
			f.DefaultDraw(cnv, f.ContentRect(true))

			content := f.ContentRect(false)
			_, gutter := f.lineNumberGutter()
			tops := []float32{content.Y + f.scrollOffset.Y}
			for _, line := range f.lines {
				tops = append(tops, tops[len(tops)-1]+max(line.Height(), f.Font.LineHeight()))
			}
			if len(f.lines) == 0 {
				tops = append(tops, tops[0]+f.Font.LineHeight())
			}
			gutterAt := func(row int) (ink, selection bool) {
				for y := int32(tops[row]) + 1; y < int32(tops[row+1])-1; y++ {
					for x := int32(content.X); x < int32(content.X+gutter)-1; x++ {
						px := pix.Pix[int(y)*int(pix.RowPixels)+int(x)]
						if px>>24 != 0 {
							ink = true
						}
						if px>>24 == 0xFF && (px>>16)&0xFF > 0xC0 && (px>>8)&0xFF < 0x40 && px&0xFF < 0x40 {
							selection = true
						}
					}
				}
				return ink, selection
			}
			tc.check(c, f, gutterAt)
		})
	}
}
