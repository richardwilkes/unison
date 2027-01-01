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
	"runtime"

	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/xos"
	"github.com/richardwilkes/unison/enums/behavior"
	"github.com/richardwilkes/unison/enums/mod"
	"github.com/richardwilkes/unison/enums/paintstyle"
	"github.com/richardwilkes/unison/enums/role"
)

// platformNeutralMouseWheelMultiplier is the MouseWheelMultiplier on every platform other than macOS, and in a headless
// session.
const platformNeutralMouseWheelMultiplier float32 = 24

var (
	_ Layout = &ScrollPanel{}
	// MouseWheelMultiplier is used by the default theme to multiply incoming mouse wheel event deltas. A headless
	// session sets it to the non-macOS value for its lifetime, then puts it back.
	MouseWheelMultiplier = func() float32 {
		switch runtime.GOOS {
		case xos.MacOS:
			return 8
		case xos.WindowsOS, xos.LinuxOS:
			return platformNeutralMouseWheelMultiplier
		default:
			return 1
		}
	}()
)

// DefaultScrollPanelTheme holds the default ScrollPanelTheme values for ScrollPanels. Modifying this data will not
// alter existing ScrollPanels, but will alter any ScrollPanels created in the future.
var DefaultScrollPanelTheme = ScrollPanelTheme{
	BackgroundInk:        ThemeSurface,
	MouseWheelMultiplier: func() float32 { return MouseWheelMultiplier },
}

// ScrollPanelTheme holds theming data for a ScrollPanel.
type ScrollPanelTheme struct {
	BackgroundInk        Ink
	MouseWheelMultiplier func() float32
}

// ScrollPanel provides a scrollable area.
type ScrollPanel struct {
	horizontalBar    *ScrollBar
	verticalBar      *ScrollBar
	columnHeaderView *Panel
	columnHeader     Paneler
	rowHeaderView    *Panel
	rowHeader        Paneler
	contentView      *Panel
	content          Paneler
	ScrollPanelTheme
	Panel
	widthBehavior  behavior.Enum
	heightBehavior behavior.Enum
	syncing        bool
	layingOut      bool
}

// NewScrollPanel creates a new scrollable area.
func NewScrollPanel() *ScrollPanel {
	s := &ScrollPanel{
		ScrollPanelTheme: DefaultScrollPanelTheme,
		horizontalBar:    NewScrollBar(true),
		verticalBar:      NewScrollBar(false),
		contentView:      NewPanel(),
	}
	s.Self = s
	s.AddChild(s.horizontalBar)
	s.AddChild(s.verticalBar)
	s.AddChild(s.contentView)
	s.SetLayout(s)
	s.horizontalBar.ChangedCallback = s.Sync
	s.verticalBar.ChangedCallback = s.Sync
	s.DrawCallback = s.DefaultDraw
	s.MouseWheelCallback = s.DefaultMouseWheel
	s.ScrollRectIntoViewCallback = s.DefaultScrollRectIntoView
	s.FrameChangeInChildHierarchyCallback = s.DefaultFrameChangeInChildHierarchy
	s.KeyDownCallback = s.DefaultKeyDown
	return s
}

// Bar returns the specified scroll bar.
func (s *ScrollPanel) Bar(horizontal bool) *ScrollBar {
	if horizontal {
		return s.horizontalBar
	}
	return s.verticalBar
}

// ColumnHeaderView returns the column header view port. May be nil, if there is no column header.
func (s *ScrollPanel) ColumnHeaderView() *Panel {
	return s.columnHeaderView
}

// ColumnHeader returns the current column header, if any.
func (s *ScrollPanel) ColumnHeader() Paneler {
	return s.columnHeader
}

// SetColumnHeader sets the current column header. May be nil.
func (s *ScrollPanel) SetColumnHeader(p Paneler) {
	if s.columnHeader != nil {
		s.columnHeader.AsPanel().RemoveFromParent()
	}
	s.columnHeader = p
	if p != nil {
		if s.columnHeaderView == nil {
			view := NewPanel()
			view.ScrollRectIntoViewCallback = func(rect geom.Rect) bool {
				return s.scrollHeaderRectIntoView(view, rect, true)
			}
			s.columnHeaderView = view
			s.AddChild(s.columnHeaderView)
		}
		s.columnHeaderView.AddChild(p)
		s.Sync()
	} else if s.columnHeaderView != nil {
		s.columnHeaderView.RemoveFromParent()
		s.columnHeaderView = nil
	}
	s.MarkForLayoutAndRedraw()
}

// RowHeaderView returns the row header view port. May be nil, if there is no row header.
func (s *ScrollPanel) RowHeaderView() *Panel {
	return s.rowHeaderView
}

// RowHeader returns the current row header, if any.
func (s *ScrollPanel) RowHeader() Paneler {
	return s.rowHeader
}

// SetRowHeader sets the current row header. May be nil.
func (s *ScrollPanel) SetRowHeader(p Paneler) {
	if s.rowHeader != nil {
		s.rowHeader.AsPanel().RemoveFromParent()
	}
	s.rowHeader = p
	if p != nil {
		if s.rowHeaderView == nil {
			view := NewPanel()
			view.ScrollRectIntoViewCallback = func(rect geom.Rect) bool {
				return s.scrollHeaderRectIntoView(view, rect, false)
			}
			s.rowHeaderView = view
			s.AddChild(s.rowHeaderView)
		}
		s.rowHeaderView.AddChild(p)
		s.Sync()
	} else if s.rowHeaderView != nil {
		s.rowHeaderView.RemoveFromParent()
		s.rowHeaderView = nil
	}
	s.MarkForLayoutAndRedraw()
}

// ContentView returns the content view port.
func (s *ScrollPanel) ContentView() *Panel {
	return s.contentView
}

// Content returns the content panel.
func (s *ScrollPanel) Content() Paneler {
	return s.content
}

// SetContent sets the content panel.
func (s *ScrollPanel) SetContent(p Paneler, widthBehavior, heightBehavior behavior.Enum) {
	if s.content != nil {
		s.content.AsPanel().RemoveFromParent()
	}
	s.content = p
	s.widthBehavior = widthBehavior
	s.heightBehavior = heightBehavior
	if p != nil {
		s.contentView.AddChild(p)
		s.Sync()
	}
	s.MarkForLayoutAndRedraw()
}

// Position returns the current scroll position.
func (s *ScrollPanel) Position() (h, v float32) {
	if s.horizontalBar != nil {
		h = s.horizontalBar.Value()
	}
	if s.verticalBar != nil {
		v = s.verticalBar.Value()
	}
	return h, v
}

// SetPosition sets the current scroll position.
func (s *ScrollPanel) SetPosition(h, v float32) {
	if s.horizontalBar != nil {
		s.horizontalBar.SetRange(h, s.horizontalBar.Extent(), s.horizontalBar.Max())
	}
	if s.verticalBar != nil {
		s.verticalBar.SetRange(v, s.verticalBar.Extent(), s.verticalBar.Max())
	}
}

// DefaultDraw provides the default drawing.
func (s *ScrollPanel) DefaultDraw(canvas *Canvas, _ geom.Rect) {
	r := s.ContentRect(true)
	paint := s.BackgroundInk.Paint(canvas, r, paintstyle.Fill)
	canvas.DrawRect(r, paint)
}

// ProvideAccessibility describes the scroll panel to assistive technologies. Nothing else is needed: the snapshot
// builder confines every node to what its ancestors leave visible, and since a scroll panel shows its content through a
// view port that is a panel in its own right, the part of the content that has been scrolled out of sight is already
// clipped away and reported as offscreen. A widget with more rows than it can show reads the visible region back with
// AccessibilityBuilder.VisibleRect.
func (s *ScrollPanel) ProvideAccessibility(b *AccessibilityBuilder) {
	if node := b.Node(); node.Role == role.Auto {
		node.Role = role.ScrollArea
	}
}

// Sync the headers and content with the current scroll state, placing each inside the border of its view.
func (s *ScrollPanel) Sync() {
	if !s.syncing {
		s.syncing = true
		defer func() { s.syncing = false }()
		if s.columnHeader != nil {
			r := s.columnHeader.AsPanel().FrameRect()
			r.Point = s.columnHeaderView.ContentRect(false).Point
			r.X -= s.horizontalBar.Value()
			s.columnHeader.AsPanel().SetFrameRect(r)
		}
		if s.rowHeader != nil {
			r := s.rowHeader.AsPanel().FrameRect()
			r.Point = s.rowHeaderView.ContentRect(false).Point
			r.Y -= s.verticalBar.Value()
			s.rowHeader.AsPanel().SetFrameRect(r)
		}
		if s.content != nil {
			r := s.content.AsPanel().FrameRect()
			r.Point = s.contentView.ContentRect(false).Point.Sub(geom.NewPoint(s.horizontalBar.Value(),
				s.verticalBar.Value()))
			s.content.AsPanel().SetFrameRect(r)
		}
		s.MarkForRedraw()
	}
}

// DefaultKeyDown provides the default key down handling.
func (s *ScrollPanel) DefaultKeyDown(keyCode KeyCode, mods mod.Modifiers, _repeat bool) bool {
	switch keyCode {
	case KeyPageUp:
		s.scrollViewByPage(-1, mods.ShiftDown())
	case KeyPageDown:
		s.scrollViewByPage(1, mods.ShiftDown())
	default:
		return false
	}
	return true
}

func (s *ScrollPanel) scrollViewByPage(direction float32, horizontal bool) {
	var bar *ScrollBar
	if horizontal {
		bar = s.horizontalBar
	} else {
		bar = s.verticalBar
	}
	extent := bar.Extent()
	bar.SetRange(bar.Value()+(direction*max(extent-SystemFont.LineHeight()*2, 0)), extent, bar.Max())
}

// DefaultMouseWheel provides the default mouse wheel handling. Each axis of the delta scrolls this panel only when it
// has room to scroll along that axis, and is otherwise left to the panels enclosing it. Reaching the end of that room
// passes nothing on.
func (s *ScrollPanel) DefaultMouseWheel(where, delta geom.Point, mods mod.Modifiers) bool {
	multiplier := s.MouseWheelMultiplier()
	rest := delta
	if wheelScroll(s.verticalBar, delta.Y, multiplier) {
		rest.Y = 0
	}
	if wheelScroll(s.horizontalBar, delta.X, multiplier) {
		rest.X = 0
	}
	switch rest {
	case geom.Point{}:
		return true
	case delta:
		return false
	}
	// Only one axis was used, so offer the other to the enclosing panels, as the window does with an unhandled event.
	inRoot := s.PointToRoot(where)
	for p := s.Parent(); p != nil; p = p.Parent() {
		if p.Enabled() && p.MouseWheelCallback != nil {
			stop := false
			SafeCall(func() { stop = p.MouseWheelCallback(p.PointFromRoot(inRoot), rest, mods) })
			if stop {
				break
			}
		}
	}
	return true
}

// wheelScroll applies a wheel delta to bar, reporting false without doing so when the delta is zero or bar has no room
// to scroll.
func wheelScroll(bar *ScrollBar, delta, multiplier float32) bool {
	if delta == 0 || bar.MaxValue() <= 0 {
		return false
	}
	if multiplier > 0 {
		delta *= multiplier
	}
	bar.SetRange(bar.Value()-delta, bar.Extent(), bar.Max())
	return true
}

// DefaultScrollRectIntoView provides the default scroll rect into view handling. The rect arrives in this panel's own
// coordinate space, which is the space the content view's frame is expressed in, and the layout has already placed that
// frame below the column header and to the right of the row header. The two are therefore compared directly. Setting
// the headers aside a second time here, as this once did, shrank the region taken to be visible by the height of the
// column header along the bottom of the view, so that a row sitting in that strip — in plain sight — was scrolled up
// out of it whenever it was selected, and an assistive technology that had just read where the row was found it had
// moved.
//
// It never reports the rect handled, so that the panels enclosing this one bring what this panel then shows of the rect
// into their own views as well, which this panel's view may lie outside of.
func (s *ScrollPanel) DefaultScrollRectIntoView(rect geom.Rect) bool {
	viewRect := s.contentViewRect()
	hAdj := computeScrollAdj(rect.X, viewRect.X, rect.Right(), viewRect.Right())
	vAdj := computeScrollAdj(rect.Y, viewRect.Y, rect.Bottom(), viewRect.Bottom())
	if hAdj != 0 {
		s.horizontalBar.SetRange(s.horizontalBar.Value()+hAdj, s.horizontalBar.Extent(), s.horizontalBar.Max())
	}
	if vAdj != 0 {
		s.verticalBar.SetRange(s.verticalBar.Value()+vAdj, s.verticalBar.Extent(), s.verticalBar.Max())
	}
	return false
}

// contentViewRect returns the region of this panel, in its own coordinates, through which the content is seen.
func (s *ScrollPanel) contentViewRect() geom.Rect {
	viewRect := s.contentView.FrameRect()
	if border := s.contentView.Border(); border != nil {
		viewRect = viewRect.Inset(border.Insets())
	}
	return viewRect
}

// scrollHeaderRectIntoView is the ScrollRectIntoViewCallback of a header view, which scrolls with the content along one
// axis only. This panel's own callback would compare the rect against the content view, beside which the header view
// lies, so this one brings the rect into the header view, hands what that shows to the panels enclosing this one and
// reports the rect handled.
func (s *ScrollPanel) scrollHeaderRectIntoView(view *Panel, rect geom.Rect, horizontal bool) bool {
	viewRect := view.ContentRect(false)
	if horizontal {
		was := s.horizontalBar.Value()
		if adj := computeScrollAdj(rect.X, viewRect.X, rect.Right(), viewRect.Right()); adj != 0 {
			s.horizontalBar.SetRange(was+adj, s.horizontalBar.Extent(), s.horizontalBar.Max())
		}
		rect.X -= s.horizontalBar.Value() - was
	} else {
		was := s.verticalBar.Value()
		if adj := computeScrollAdj(rect.Y, viewRect.Y, rect.Bottom(), viewRect.Bottom()); adj != 0 {
			s.verticalBar.SetRange(was+adj, s.verticalBar.Extent(), s.verticalBar.Max())
		}
		rect.Y -= s.verticalBar.Value() - was
	}
	if s.parent != nil {
		s.parent.ScrollRectIntoView(view.RectTo(clampRect(rect, viewRect), s.parent))
	}
	return true
}

// computeScrollAdj returns how far to scroll along one axis to bring the content into view: by the least that shows all
// of it when it fits, else so that its leading edge meets the view's. Content that already fills the view is as visible
// as it can be, so it is left where it is.
func computeScrollAdj(contentTopLeft, viewTopLeft, contentBottomRight, viewBottomRight float32) float32 {
	if contentTopLeft <= viewTopLeft && contentBottomRight >= viewBottomRight {
		return 0
	}
	if contentTopLeft < viewTopLeft {
		return contentTopLeft - viewTopLeft
	}
	if contentBottomRight > viewBottomRight {
		if contentBottomRight-contentTopLeft <= viewBottomRight-viewTopLeft {
			return contentBottomRight - viewBottomRight
		}
		return contentTopLeft - viewTopLeft
	}
	return 0
}

// DefaultFrameChangeInChildHierarchy provides the default frame change in child hierarchy handling.
func (s *ScrollPanel) DefaultFrameChangeInChildHierarchy(_ *Panel) {
	if s.syncing || s.layingOut {
		// Frame changes triggered while syncing are position-only (scrolling) and never require a re-layout. Those
		// triggered by PerformLayout come before it has resized everything, so it clamps the scroll itself instead.
		return
	}
	if s.content != nil {
		// Removing blank space past the end of the content is a change in scroll position, so adjust the scroll bars
		// rather than moving the content (and headers) directly. Sync derives their positions from the bar values, so
		// repositioning only the content here would leave the two disagreeing: with a now-stale bar value, the Sync
		// below would immediately undo the move, and that frame change would re-enter this handler and recurse until
		// the stack overflowed. Updating the bars keeps them the single source of truth and lets Sync settle in one
		// pass. The blank space is found from the bar values too, as a border change leaves the content's position
		// stale until the next Sync.
		view := s.contentView.ContentRect(false).Size
		size := s.content.AsPanel().FrameRect().Size
		if limit := max(size.Width-view.Width, 0); s.horizontalBar.Value() > limit {
			s.horizontalBar.SetRange(limit, s.horizontalBar.Extent(), s.horizontalBar.Max())
		}
		if limit := max(size.Height-view.Height, 0); s.verticalBar.Value() > limit {
			s.verticalBar.SetRange(limit, s.verticalBar.Extent(), s.verticalBar.Max())
		}
		s.MarkForLayoutAndRedraw()
		s.Sync()
	}
}

// LayoutSizes implements the Layout interface.
func (s *ScrollPanel) LayoutSizes(_ *Panel, hint geom.Size) (minSize, prefSize, maxSize geom.Size) {
	if s.content != nil {
		_, prefSize, _ = s.content.AsPanel().Sizes(hint)
	}
	minSize.Width = s.verticalBar.MinimumThickness
	minSize.Height = s.horizontalBar.MinimumThickness
	if s.columnHeaderView != nil {
		_, p, _ := s.columnHeader.AsPanel().Sizes(geom.NewSize(hint.Width, 0))
		minSize.Height += p.Height
		prefSize.Height += p.Height
		if border := s.columnHeaderView.Border(); border != nil {
			insets := border.Insets()
			minSize.Height += insets.Height()
			prefSize.Height += insets.Height()
		}
	}
	if s.rowHeaderView != nil {
		_, p, _ := s.rowHeader.AsPanel().Sizes(geom.NewSize(0, hint.Height))
		minSize.Width += p.Width
		prefSize.Width += p.Width
		if border := s.rowHeaderView.Border(); border != nil {
			insets := border.Insets()
			minSize.Width += insets.Width()
			prefSize.Width += insets.Width()
		}
	}
	if border := s.contentView.Border(); border != nil {
		insets := border.Insets().Size()
		minSize = minSize.Add(insets)
		prefSize = prefSize.Add(insets)
	}
	if border := s.Border(); border != nil {
		insets := border.Insets().Size()
		minSize = minSize.Add(insets)
		prefSize = prefSize.Add(insets)
	}
	return minSize, prefSize, MaxSize(prefSize)
}

// viewFrames returns the frames that this panel's current size calls for giving the content view and the header views.
// The frame of a header view that isn't present is empty.
func (s *ScrollPanel) viewFrames() (content, columnHeader, rowHeader geom.Rect) {
	// Lay out from the content rect rather than the frame rect so the ScrollPanel's own border is honored. LayoutSizes
	// adds those insets to the reported sizes, so ignoring them here would draw the content view and scroll bars on top
	// of the border.
	content = s.ContentRect(false)
	columnHeaderTop := content.Y
	if s.columnHeaderView != nil {
		_, p, _ := s.columnHeader.AsPanel().Sizes(geom.NewSize(content.Width, 0))
		height := min(content.Height, p.Height)
		if border := s.columnHeaderView.Border(); border != nil {
			height += border.Insets().Height()
		}
		content.Y += height
		content.Height -= height
	}
	if s.rowHeaderView != nil {
		_, p, _ := s.rowHeader.AsPanel().Sizes(geom.NewSize(0, content.Height))
		rowHeader = content
		rowHeader.Width = min(content.Width, p.Width)
		if border := s.rowHeaderView.Border(); border != nil {
			rowHeader.Width += border.Insets().Width()
		}
		content.X += rowHeader.Width
		content.Width -= rowHeader.Width
	}
	if s.columnHeaderView != nil {
		_, p, _ := s.columnHeader.AsPanel().Sizes(geom.NewSize(content.Width, 0))
		columnHeader = content
		columnHeader.Y = columnHeaderTop
		columnHeader.Height = min(content.Height, p.Height)
		if border := s.columnHeaderView.Border(); border != nil {
			columnHeader.Height += border.Insets().Height()
		}
	}
	return content, columnHeader, rowHeader
}

// viewSize returns the size of the region through which the content is seen, scroll bars included, that this panel's
// current size calls for, whether or not it has been laid out at that size yet.
func (s *ScrollPanel) viewSize() geom.Size {
	r, _, _ := s.viewFrames()
	if border := s.contentView.Border(); border != nil {
		r = r.Inset(border.Insets())
	}
	return r.Size
}

// PerformLayout implements the Layout interface.
func (s *ScrollPanel) PerformLayout(_ *Panel) {
	s.layingOut = true
	defer func() { s.layingOut = false }()
	r, columnHeaderFrame, rowHeaderFrame := s.viewFrames()
	if s.rowHeaderView != nil {
		s.rowHeaderView.SetFrameRect(rowHeaderFrame)
	}
	if s.columnHeaderView != nil {
		s.columnHeaderView.SetFrameRect(columnHeaderFrame)
	}
	viewContent := r
	if border := s.contentView.Border(); border != nil {
		viewContent = viewContent.Inset(border.Insets())
	}
	var contentSize geom.Size
	if s.content != nil {
		var hint geom.Size
		if s.widthBehavior == behavior.Follow || s.widthBehavior == behavior.HintedFill {
			hint.Width = viewContent.Width
		}
		if s.heightBehavior == behavior.Follow || s.heightBehavior == behavior.HintedFill {
			hint.Height = viewContent.Height
		}
		_, contentSize, _ = s.content.AsPanel().Sizes(hint)
		switch s.widthBehavior {
		case behavior.Fill, behavior.HintedFill:
			if contentSize.Width < viewContent.Width {
				contentSize.Width = viewContent.Width
			}
		case behavior.Follow:
			contentSize.Width = viewContent.Width
		}
		switch s.heightBehavior {
		case behavior.Fill, behavior.HintedFill:
			if contentSize.Height < viewContent.Height {
				contentSize.Height = viewContent.Height
			}
		case behavior.Follow:
			contentSize.Height = viewContent.Height
		}
		cr := s.content.AsPanel().FrameRect()
		cr.Size = contentSize
		s.content.AsPanel().SetFrameRect(cr)
	}
	vBarNeeded := viewContent.Height < contentSize.Height
	hBarNeeded := viewContent.Width < contentSize.Width
	bothNeeded := vBarNeeded && hBarNeeded
	var height, width float32
	if vBarNeeded {
		height = viewContent.Height
	}
	if hBarNeeded {
		width = viewContent.Width
	}
	s.verticalBar.SetRange(s.verticalBar.Value(), viewContent.Height, contentSize.Height)
	s.horizontalBar.SetRange(s.horizontalBar.Value(), viewContent.Width, contentSize.Width)
	if bothNeeded {
		width -= s.verticalBar.MinimumThickness
		height -= s.horizontalBar.MinimumThickness
	}
	s.verticalBar.SetFrameRect(geom.NewRect(viewContent.Right()-s.verticalBar.MinimumThickness, viewContent.Y,
		s.verticalBar.MinimumThickness, height))
	s.horizontalBar.SetFrameRect(geom.NewRect(viewContent.X, viewContent.Bottom()-s.horizontalBar.MinimumThickness,
		width, s.horizontalBar.MinimumThickness))
	s.contentView.SetFrameRect(r)
	if s.columnHeaderView != nil {
		vr := s.columnHeaderView.ContentRect(false)
		r = s.columnHeader.AsPanel().FrameRect()
		r.Height = vr.Height
		r.Width = max(vr.Width, contentSize.Width)
		s.columnHeader.AsPanel().SetFrameRect(r)
	}
	if s.rowHeaderView != nil {
		vr := s.rowHeaderView.ContentRect(false)
		r = s.rowHeader.AsPanel().FrameRect()
		r.Width = vr.Width
		r.Height = max(vr.Height, contentSize.Height)
		s.rowHeader.AsPanel().SetFrameRect(r)
	}
	// Synced even when the scroll state is unchanged, as a view's border may have moved.
	s.Sync()
}
