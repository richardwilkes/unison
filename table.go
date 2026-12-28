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
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/i18n"
	"github.com/richardwilkes/toolbox/v3/tid"
	"github.com/richardwilkes/toolbox/v3/uti"
	"github.com/richardwilkes/toolbox/v3/xmath"
	"github.com/richardwilkes/unison/accessibility"
	"github.com/richardwilkes/unison/drag"
	"github.com/richardwilkes/unison/enums/behavior"
	"github.com/richardwilkes/unison/enums/check"
	"github.com/richardwilkes/unison/enums/mod"
	"github.com/richardwilkes/unison/enums/paintstyle"
	"github.com/richardwilkes/unison/enums/role"
)

// TableDragData holds the data from a table row drag.
type TableDragData[T TableRowConstraint[T]] struct {
	Table *Table[T] // The view the drag started in; use SameTable to compare it with another
	Rows  []T
}

// ColumnInfo holds column information.
type ColumnInfo struct {
	ID          int
	Current     float32
	Minimum     float32
	Maximum     float32
	AutoMinimum float32
	AutoMaximum float32
}

// resizable returns true if the user should be permitted to resize the column, i.e. its Minimum and Maximum don't pin
// it to a single width. A Maximum of 0 or less means "no maximum", matching how the resize clamping treats it, so a
// column with only a Minimum set remains resizable.
func (c *ColumnInfo) resizable() bool {
	return c.Minimum <= 0 || c.Maximum <= 0 || c.Minimum < c.Maximum
}

type tableCache[T TableRowConstraint[T]] struct {
	row    T
	parent int
	depth  int
	height float32
}

// keptRowHeight is the height a row was measured at, along with what that turned on besides what the row shows and the
// column widths.
type keptRowHeight struct {
	height float32
	indent float32 // What the row's depth took from the width of the hierarchy column
}

type tableHitRect struct {
	handler func()
	geom.Rect
}

// dragTableData is actually a *TableDragData[T], but cannot be stored with the originating table since it must be
// accessible from the drag data. All access occurs on the UI thread during a single drag & drop operation, so only
// one drag can be in flight at a time and no synchronization is required.
var dragTableData any

// DefaultTableTheme holds the default TableTheme values for Tables. Modifying this data will not alter existing Tables,
// but will alter any Tables created in the future.
var DefaultTableTheme = TableTheme{
	BackgroundInk:                  ThemeBelowSurface,
	OnBackgroundInk:                ThemeOnBelowSurface,
	BandingInk:                     ThemeBanding,
	OnBandingInk:                   ThemeOnBanding,
	InteriorDividerInk:             ThemeAboveSurface,
	SelectionInk:                   ThemeFocus,
	OnSelectionInk:                 ThemeOnFocus,
	InactiveSelectionInk:           ThemeMutedFocus,
	OnInactiveSelectionInk:         ThemeOnMutedFocus,
	IndirectSelectionInk:           ThemeDeeperFocus,
	OnIndirectSelectionInk:         ThemeOnDeeperFocus,
	InactiveIndirectSelectionInk:   ThemeDeepMutedFocus,
	OnInactiveIndirectSelectionInk: ThemeOnDeepMutedFocus,
	Padding:                        geom.NewUniformInsets(4),
	HierarchyIndent:                16,
	MinimumRowHeight:               16,
	ColumnResizeSlop:               4,
	ShowColumnDivider:              true,
	ShowFirstColumnDivider:         true,
	ShowLastColumnDivider:          true,
}

// TableTheme holds theming data for a Table.
type TableTheme struct {
	BackgroundInk                  Ink
	OnBackgroundInk                Ink
	BandingInk                     Ink
	OnBandingInk                   Ink
	InteriorDividerInk             Ink
	SelectionInk                   Ink
	OnSelectionInk                 Ink
	InactiveSelectionInk           Ink
	OnInactiveSelectionInk         Ink
	IndirectSelectionInk           Ink
	OnIndirectSelectionInk         Ink
	InactiveIndirectSelectionInk   Ink
	OnInactiveIndirectSelectionInk Ink
	Padding                        geom.Insets
	HierarchyColumnID              int
	HierarchyIndent                float32
	MinimumRowHeight               float32
	ColumnResizeSlop               float32
	ShowRowDivider                 bool
	ShowColumnDivider              bool
	ShowFirstColumnDivider         bool
	ShowLastColumnDivider          bool
}

// Table provides a control that can display data in columns and rows.
//
// The keyboard moves the person through the table at one of two levels. At row level, which is where the table starts
// and where a click that does not land in a widget the cell holds leaves it, Up and Down move the lead row — the row
// the person is on, reported by LeadRowIndex() — Home and End move to the first and last row, Shift with any of them
// extends the selection, and Left and Right close and open containers. At cell level, a cursor sits on one cell of the
// lead row: the table draws a ring around that cell and reports the keyboard focus on it to an assistive technology, so
// that a screen reader reads out the cells of a row as the person moves across them. Right on a row that has no
// container to open enters cell level on the first column and then moves the cursor to the right, Left moves it to the
// left and steps back out to row level from the first column, Home and End move it to the first and last column, and
// Escape leaves cell level. Up and Down move rows as they do at row level, keeping the column. Return and Enter start
// editing the cell when it holds a widget that takes the focus, and, when it does not, are left to the window exactly
// as they are at row level, where the default button is what answers them. Space presses what the cell holds, such as a
// check box, and falls back to DoubleClickCallback when the cell holds nothing to press, which is what it does at row
// level. LeadColumnIndex() reports the column the cursor is on, or -1 at row level, and SetLeadCell() puts it wherever
// it is wanted, which is also what an assistive technology asking to focus a cell does. The selection stays row-based
// throughout: the cursor moves within the lead row without changing what is selected, and a row it is put on from
// outside the selection — SetLeadCell, or the focus arriving in one of its cells — becomes the whole of the selection.
//
// A cell may contain a widget that takes the keyboard focus, such as a Field. Clicking such a widget focuses it and
// lets the user work in it in place, Tab and Shift-Tab move the focus to the next or previous focusable cell in
// row-major order and leave the table once there are none left in that direction, and Return, Enter or Escape hand the
// focus back to the table. FocusCell() starts the same thing programmatically and FocusedCell() reports which cell, if
// any, currently holds the focus. A row that supplies such a widget must hand back the same instance from every
// ColumnCell() call, since a freshly created one would have neither the focus nor the state the user put into it.
//
// One table can be shown by several views, such as the pages of a document, each a *Table made by NewView and showing
// its own range of the rows (see SetDrawRowRange). The views share the model, the rows, the columns, the selection, the
// cell holding the focus, the theme and the callbacks, while each sizes, draws, hit-tests, scrolls and describes its
// own rows. The keyboard focus follows the person from view to view, and the views in a window are a single tab stop
// between them.
//
// The exported fields every view shares are promoted from an unexported struct, so the struct below does not show them:
// SelectionChangedCallback and DoubleClickCallback; DragRemovedRowsCallback, called whenever a drag removes one or more
// rows from a model, but only if the source and destination tables were different; DropOccurredCallback, called
// whenever a drop occurs that modifies the model; Columns; Model; PreventUserColumnResize; and the embedded TableTheme.
type Table[T TableRowConstraint[T]] struct {
	*tableState[T]
	header                  *TableHeader[T]
	lastSel                 tid.TID
	interactionRowID        tid.TID // The ID of the row at interactionRow when the press set it
	lastMouseMotionRowID    tid.TID // The ID of the row at lastMouseMotionRow when the pointer came to it
	hitRects                []tableHitRect
	lastMouseEnterCellPanel *Panel
	lastMouseDownCellPanel  *Panel
	Panel
	pressedHitRect        geom.Rect
	interactionRow        int
	interactionColumn     int
	lastMouseMotionRow    int
	lastMouseMotionColumn int
	startRow              int
	endBeforeRow          int
	columnResizeStart     float32
	columnResizeBase      float32
	columnResizeOverhead  float32
	wasDragged            bool
	dividerDrag           bool
	noScrollOnFocus       bool
	hasRange              bool
}

// tableState holds what every view of a table shares. It has no methods, since one would be ambiguous with Panel's
// through Table.
type tableState[T TableRowConstraint[T]] struct {
	SelectionChangedCallback func()
	DoubleClickCallback      func()
	DragRemovedRowsCallback  func() // Called whenever a drag removes one or more rows from a model, but only if the source and destination tables were different.
	DropOccurredCallback     func() // Called whenever a drop occurs that modifies the model.
	Columns                  []ColumnInfo
	Model                    TableModel[T]
	filteredRows             []T              // Note that we use the difference between nil and an empty slice here
	filterMatches            map[tid.TID]bool // The rows that passed a hierarchical filter, by ID
	filterChildren           map[tid.TID][]T  // The children a hierarchical filter kept, by the ID of their parent
	filterRoots              []T              // The root rows a hierarchical filter kept
	selMap                   map[tid.TID]bool
	selAnchor                tid.TID
	lead                     tid.TID
	rowCache                 []tableCache[T]
	rowHeights               map[tid.TID]keptRowHeight // See keepRowHeights; nil while the row cache alone has them
	views                    []*Table[T]               // The primary view first
	// Cells are normally ephemeral: the table points a cell's parent at itself just long enough to draw it or forward
	// one event to it, then detaches it again. That can't work for a cell whose widget takes the keyboard focus, since
	// the window dispatches keys, redraws and scrolling by walking up the parent chain from Window.focus, and
	// Window.Focus() moves the focus elsewhere the moment it finds it detached. The cell holding the focus is therefore
	// left installed in the table until it loses the focus. These two fields, plus focusedCellRowIndex and
	// focusedCellColumn further down, track which cell that is and where it lives, so it can be recognized again among
	// the panels the row hands back from ColumnCell(). leadColumn, alongside them, is the column the cell cursor is on,
	// or -1 when the person is at row level; it is reconciled with the lead row by leadCell(), which is what everything
	// consults for it.
	focusedCell    *Panel
	focusedCellRow T
	TableTheme
	rowHeightsTheme          uint64 // The themeGeneration the rows were last all measured under
	focusedCellRowIndex      int
	focusedCellColumn        int
	leadColumn               int
	measuredRows             int // How many rows, from the first, of the row cache hold their heights; see measureRows
	PreventUserColumnResize  bool
	awaitingSizeColumnsToFit bool
	awaitingSyncToModel      bool
	selNeedsPrune            bool
	hasHierarchy             bool
	hierarchicalFilter       bool // Set while the filter in force keeps the hierarchy (see ApplyHierarchicalFilter)
}

// NewTable creates a new Table control.
func NewTable[T TableRowConstraint[T]](model TableModel[T]) *Table[T] {
	t := &Table[T]{
		tableState: &tableState[T]{
			TableTheme:          DefaultTableTheme,
			Model:               model,
			selMap:              make(map[tid.TID]bool),
			focusedCellRowIndex: -1,
			focusedCellColumn:   -1,
			leadColumn:          -1,
		},
	}
	t.views = []*Table[T]{t}
	t.initView()
	return t
}

// initView sets up what a view holds for itself. NewTable and NewView both use it, so that the two cannot drift.
func (t *Table[T]) initView() {
	t.interactionRow = -1
	t.interactionColumn = -1
	t.lastMouseMotionRow = -1
	t.lastMouseMotionColumn = -1
	t.Self = t
	t.SetFocusable(true)
	t.SetSizer(t.DefaultSizes)
	t.GainedFocusCallback = t.DefaultFocusGained
	t.DrawCallback = t.DefaultDraw
	t.UpdateCursorCallback = t.DefaultUpdateCursorCallback
	t.UpdateTooltipCallback = t.DefaultUpdateTooltipCallback
	t.MouseMoveCallback = t.DefaultMouseMove
	t.MouseDownCallback = t.DefaultMouseDown
	t.MouseDragCallback = t.DefaultMouseDrag
	t.MouseUpCallback = t.DefaultMouseUp
	t.MouseEnterCallback = t.DefaultMouseEnter
	t.MouseExitCallback = t.DefaultMouseExit
	t.KeyDownCallback = t.DefaultKeyDown
	t.InstallCmdHandlers(SelectAllItemID, AlwaysEnabled, func(_ any) { t.SelectAll() })
}

// NewView creates another view of this table: a panel that shares the table's model, rows, columns, selection, focused
// cell, theme, callbacks and ClientData, but is laid out, drawn and interacted with on its own, showing the rows from
// start up to, but not including, endBefore, and none when that range is empty (see SetDrawRowRange). It starts with
// this view's RefKey, border, enabled state and accessibility name, description and role. Headers, drag support and
// drop support are per view, so install them on each view that needs them.
func (t *Table[T]) NewView(start, endBefore int) *Table[T] {
	v := &Table[T]{tableState: t.tableState}
	v.data = t.ClientData()
	v.RefKey = t.RefKey
	v.border = t.border
	v.disabled = t.disabled
	v.Accessibility.Name = t.Accessibility.Name
	v.Accessibility.Description = t.Accessibility.Description
	v.Accessibility.Role = t.Accessibility.Role
	v.initView()
	v.SetDrawRowRange(start, endBefore)
	t.views = append(t.views, v)
	return v
}

// Primary returns the view NewTable created.
func (t *Table[T]) Primary() *Table[T] {
	return t.views[0]
}

// Views returns the views of this table, the primary first.
func (t *Table[T]) Views() []*Table[T] {
	return slices.Clone(t.views)
}

// RemoveView removes v from this table's views, reporting false if v is the primary view or not one of them. A cell
// holding the keyboard focus that v was showing moves to a view left in the window whose focus it holds, preferring
// one showing its row, and is let go of when there is none; the keyboard focus, when v holds it, moves to the view that
// holds the table's tab stop (see TabStopPanel). Take v out of its parent as well, before or after; it must not be used
// afterwards.
func (t *Table[T]) RemoveView(v *Table[T]) bool {
	i := slices.Index(t.views, v)
	if i < 1 {
		return false
	}
	// v may already have been taken out of its parent, which leaves its window's focus pointing at it.
	wnd := v.Window()
	if wnd == nil {
		wnd = t.anyWindow()
	}
	hadFocus := wnd != nil && wnd.focus == v.AsPanel()
	t.views = slices.Delete(t.views, i, i+1)
	if cell := t.focusedCell; cell != nil && cell.parent == v.AsPanel() {
		if row := t.RowToIndex(t.focusedCellRow); row != -1 {
			cell.parent = nil
			if cellWnd := t.focusWindowWithin(cell); cellWnd != nil {
				if host := t.views[0].cellHostIn(row, cellWnd); host != nil {
					cell.parent = host.AsPanel()
				}
			}
		}
	}
	t.validateFocusedCell()
	if hadFocus {
		if other := t.tabStopViewWithin(wnd.Content()); other != nil {
			other.RequestFocusWithoutScroll()
		}
	}
	return true
}

// FocusedView returns the view holding the keyboard focus, or showing the cell that holds it, or nil if there is none.
func (t *Table[T]) FocusedView() *Table[T] {
	for _, v := range t.views {
		if v.holdsFocus() {
			return v
		}
	}
	return nil
}

// holdsFocus returns true if this view holds its window's keyboard focus, or shows the cell that holds it.
func (t *Table[T]) holdsFocus() bool {
	wnd := t.Window()
	if wnd == nil {
		return false
	}
	focus := wnd.CurrentFocus()
	return focus != nil && (focus == t.AsPanel() ||
		(t.focusedCell != nil && t.focusedCell.parent == t.AsPanel() && panelContains(t.focusedCell, focus)))
}

// ViewForRow returns the view showing the row at the given index, or the primary view when none does. While there is
// more than one view, a row is shown by the first view whose range holds it (see SetDrawRowRange) that is in a window,
// with neither it nor any of its ancestors hidden.
func (t *Table[T]) ViewForRow(row int) *Table[T] {
	if v := t.claimingView(row); v != nil {
		return v
	}
	return t.views[0]
}

// claimingView returns the view showing the row at the given index: the only view, when there is just one, and
// otherwise the first view shown in a window (see shown) whose range holds the row, or nil.
func (t *Table[T]) claimingView(row int) *Table[T] {
	if len(t.views) == 1 {
		return t.views[0]
	}
	for _, v := range t.views {
		if v.claims(row) {
			return v
		}
	}
	return nil
}

// claimingViewIn returns the first view in wnd that shows the row at the given index (see claims) and, when focusable
// is true, can take the keyboard focus, or nil.
func (t *Table[T]) claimingViewIn(row int, wnd *Window, focusable bool) *Table[T] {
	for _, v := range t.views {
		if v.Window() == wnd && (!focusable || v.Focusable()) && v.claims(row) {
			return v
		}
	}
	return nil
}

// rowViewIn returns the first view in wnd that shows the row at the given index (see claims), or nil. Unlike
// claimingViewIn, it also requires the row to lie within the view's range, which a lone view's claim does not.
func (t *Table[T]) rowViewIn(row int, wnd *Window) *Table[T] {
	if v := t.claimingViewIn(row, wnd, false); v != nil {
		if _, ok := v.rowTop(row); ok {
			return v
		}
	}
	return nil
}

// claims returns true if this view shows the row at the given index, as claimingView decides it.
func (t *Table[T]) claims(row int) bool {
	if len(t.views) == 1 {
		return t.views[0] == t
	}
	if !t.shown() {
		return false
	}
	start, end := t.CurrentDrawRowRange()
	return row >= start && row < end
}

// shown returns true if this view is in a window and neither it nor any of its ancestors is hidden.
func (t *Table[T]) shown() bool {
	for p := t.AsPanel(); p != nil; p = p.parent {
		if p.Hidden {
			return false
		}
	}
	return t.Window() != nil
}

// reachableWithin returns true if this view is scope or lies beneath it, with neither it nor any panel between them
// hidden, which is what a traversal of scope's subtree requires to reach it.
func (t *Table[T]) reachableWithin(scope *Panel) bool {
	for p := t.AsPanel(); p != nil; p = p.parent {
		if p == scope {
			return true
		}
		if p.Hidden {
			return false
		}
	}
	return false
}

// anyWindow returns the window of this view, or else of the first view of the table that is in one.
func (t *Table[T]) anyWindow() *Window {
	if wnd := t.Window(); wnd != nil {
		return wnd
	}
	for _, v := range t.views {
		if wnd := v.Window(); wnd != nil {
			return wnd
		}
	}
	return nil
}

// focusWindowWithin returns the window of this view, or else of another view of this table, whose raw focus pointer
// lies within p, or nil. The raw pointer is what says so for a cell that is cut off from its window; see
// adoptCellIfFocused.
func (t *Table[T]) focusWindowWithin(p *Panel) *Window {
	if wnd := t.Window(); wnd != nil && wnd.focus != nil && panelContains(p, wnd.focus) {
		return wnd
	}
	for _, v := range t.views {
		if v != t {
			if wnd := v.Window(); wnd != nil && wnd.focus != nil && panelContains(p, wnd.focus) {
				return wnd
			}
		}
	}
	return nil
}

// cellHostIn returns the view a cell holding wnd's keyboard focus on the row at the given index is attached to, which
// keeps it in wnd: this view when it is in wnd and shows the row, else the first view of wnd showing the row, else this
// view when it is in wnd, else the first view in wnd, or nil if there is none.
func (t *Table[T]) cellHostIn(row int, wnd *Window) *Table[T] {
	inWnd := t.Window() == wnd
	if inWnd && t.claims(row) {
		return t
	}
	if v := t.claimingViewIn(row, wnd, false); v != nil {
		return v
	}
	if inWnd {
		return t
	}
	for _, v := range t.views {
		if v.Window() == wnd {
			return v
		}
	}
	return nil
}

// focusedCellHost returns the view the focused cell is attached to, or nil.
func (t *Table[T]) focusedCellHost() *Table[T] {
	if t.focusedCell == nil {
		return nil
	}
	for _, v := range t.views {
		if v.AsPanel() == t.focusedCell.parent {
			return v
		}
	}
	return nil
}

// yieldsTabStop implements sharedTabStop: the views of a table share one tab stop, held within scope by
// tabStopViewWithin.
func (t *Table[T]) yieldsTabStop(scope *Panel) bool {
	return len(t.views) > 1 && t.tabStopViewWithin(scope) != t
}

// TabStopPanel implements TabStopHolder, returning the view holding the table's tab stop in this view's window or, when
// this view is in none, in the window of the first view that is in one (see tabStopViewWithin). It returns nil if no
// view is in a window or none in that window can take the focus.
func (t *Table[T]) TabStopPanel() *Panel {
	if wnd := t.anyWindow(); wnd != nil {
		if v := t.tabStopViewWithin(wnd.Content()); v != nil {
			return v.AsPanel()
		}
	}
	return nil
}

// tabStopViewWithin returns the view holding the table's tab stop within scope, chosen from the views a traversal of
// scope reaches that can take the focus: the focused view, else the view showing the row the person is on, else the
// view showing the first row, else the first of them, or nil if there are none.
func (t *Table[T]) tabStopViewWithin(scope *Panel) *Table[T] {
	row := t.axCurrentRow()
	var onRow, onFirstRow, first *Table[T]
	for _, v := range t.views {
		if !v.Focusable() || !v.reachableWithin(scope) {
			continue
		}
		if v.holdsFocus() {
			return v
		}
		if first == nil {
			first = v
		}
		if onRow == nil && v.claims(row) {
			onRow = v
		}
		if onFirstRow == nil && v.claims(0) {
			onFirstRow = v
		}
	}
	switch {
	case onRow != nil:
		return onRow
	case onFirstRow != nil:
		return onFirstRow
	default:
		return first
	}
}

// isView returns true if p is one of this table's views.
func (t *Table[T]) isView(p *Panel) bool {
	if p == nil {
		return false
	}
	for _, v := range t.views {
		if v.AsPanel() == p {
			return true
		}
	}
	return false
}

// SameTable returns true if a and b are views of the same table, or are both nil.
func SameTable[T TableRowConstraint[T]](a, b *Table[T]) bool {
	return a == b || (a != nil && b != nil && a.tableState == b.tableState)
}

// MarkForRedraw marks this view and every other view of the table for redraw.
func (t *Table[T]) MarkForRedraw() {
	t.Panel.MarkForRedraw()
	for _, v := range t.views {
		if v != t {
			v.Panel.MarkForRedraw()
		}
	}
}

// fitViewFrames sets the size of each view's frame to its preferred size and marks each for layout, so that whatever
// holds the views lays them out again around their new sizes. The views are walked over a copy, since a
// FrameChangeCallback may change them.
func (t *Table[T]) fitViewFrames() {
	for _, v := range slices.Clone(t.views) {
		_, pref, _ := v.DefaultSizes(geom.Size{})
		rect := v.FrameRect()
		rect.Size = pref
		v.SetFrameRect(rect)
		v.MarkForLayoutRecursivelyUpward()
	}
}

// ColumnIndexForID returns the column index with the given ID, or -1 if not found.
func (t *Table[T]) ColumnIndexForID(id int) int {
	for i, c := range t.Columns {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// SetDrawRowRange restricts this view to the rows from start up to, but not including, endBefore. The view sizes,
// draws, hit-tests and describes those rows alone, measuring from the first of them, and stays fully interactive, so a
// table can be split across several views, such as the pages of a document; see NewView. The view shows only the part
// of the range the table has rows for, so an empty range, or one that rows removed later leave empty, shows no rows;
// ClearDrawRowRange is what lets the view show every row again.
func (t *Table[T]) SetDrawRowRange(start, endBefore int) {
	t.startRow = start
	t.endBeforeRow = endBefore
	t.hasRange = true
}

// ClearDrawRowRange clears any restricted range for this view, so that it shows every row.
func (t *Table[T]) ClearDrawRowRange() {
	t.startRow = 0
	t.endBeforeRow = 0
	t.hasRange = false
}

// CurrentDrawRowRange returns the range of rows this view sizes, draws and interacts with: the range set by
// SetDrawRowRange, cut back to the rows the table has, or every row when no range is set.
func (t *Table[T]) CurrentDrawRowRange() (start, endBefore int) {
	n := len(t.rowCache)
	if t.hasRange {
		start = min(max(t.startRow, 0), n)
		return start, min(max(t.endBeforeRow, start), n)
	}
	return 0, n
}

// rowTop returns the y coordinate of the top of the row in this view, or false if the view does not show the row.
func (t *Table[T]) rowTop(row int) (y float32, ok bool) {
	start, end := t.CurrentDrawRowRange()
	if row < start || row >= end {
		return 0, false
	}
	if border := t.Border(); border != nil {
		y = border.Insets().Top
	}
	for r := start; r < row; r++ {
		y += t.rowCache[r].height
		if t.ShowRowDivider {
			y++
		}
	}
	return y, true
}

// CurrentHierarchyIndent returns the current hierarchy indent, which will be 0 if the table has no containers.
func (t *Table[T]) CurrentHierarchyIndent() float32 {
	if t.hasHierarchy {
		return t.HierarchyIndent
	}
	return 0
}

func (t *Table[T]) leadingColumnDividerWidth() float32 {
	if t.ShowColumnDivider && t.ShowFirstColumnDivider {
		return 1
	}
	return 0
}

// DefaultDraw provides the default drawing.
func (t *Table[T]) DefaultDraw(canvas *Canvas, dirty geom.Rect) {
	t.validateFocusedCell()
	focused := t.hasFocus()
	selectionInk := t.SelectionInk
	indirectSelectionInk := t.IndirectSelectionInk
	if !focused {
		selectionInk = t.InactiveSelectionInk
		indirectSelectionInk = t.InactiveIndirectSelectionInk
	}

	backgroundPaint := t.BackgroundInk.Paint(canvas, dirty, paintstyle.Fill)
	canvas.DrawRect(dirty, backgroundPaint)

	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}

	var firstCol int
	x := insets.Left + t.leadingColumnDividerWidth()
	for i := range t.Columns {
		x1 := x + t.Columns[i].Current
		if t.ShowColumnDivider && (t.ShowLastColumnDivider || i < len(t.Columns)-1) {
			x1++
		}
		if x1 >= dirty.X {
			break
		}
		x = x1
		firstCol = i + 1
	}

	startRow, endBeforeRow := t.CurrentDrawRowRange()
	y := insets.Top
	for i := startRow; i < endBeforeRow; i++ {
		y1 := y + t.rowCache[i].height
		if t.ShowRowDivider {
			y1++
		}
		if y1 >= dirty.Y {
			break
		}
		y = y1
		startRow = i + 1
	}

	lastY := dirty.Bottom()
	rect := dirty
	rect.Y = y
	for r := startRow; r < endBeforeRow && rect.Y < lastY; r++ {
		rect.Height = t.rowCache[r].height
		if t.IsRowOrAnyParentSelected(r) {
			var rowInk Ink
			if t.IsRowSelected(r) {
				rowInk = selectionInk
			} else {
				rowInk = indirectSelectionInk
			}
			paint := rowInk.Paint(canvas, rect, paintstyle.Fill)
			canvas.DrawRect(rect, paint)
		} else if r%2 == 1 {
			paint := t.BandingInk.Paint(canvas, rect, paintstyle.Fill)
			canvas.DrawRect(rect, paint)
		}
		rect.Y += t.rowCache[r].height
		if t.ShowRowDivider && r != endBeforeRow-1 {
			rect.Height = 1
			paint := t.InteriorDividerInk.Paint(canvas, rect, paintstyle.Fill)
			canvas.DrawRect(rect, paint)
			rect.Y++
		}
	}

	if t.ShowColumnDivider {
		rect = dirty
		rect.Width = 1
		if firstCol == 0 && t.leadingColumnDividerWidth() > 0 {
			rect.X = insets.Left
			paint := t.InteriorDividerInk.Paint(canvas, rect, paintstyle.Fill)
			canvas.DrawRect(rect, paint)
		}
		rect.X = x
		lastCol := len(t.Columns)
		if !t.ShowLastColumnDivider {
			lastCol--
		}
		for c := firstCol; c < lastCol; c++ {
			rect.X += t.Columns[c].Current
			paint := t.InteriorDividerInk.Paint(canvas, rect, paintstyle.Fill)
			canvas.DrawRect(rect, paint)
			rect.X++
		}
	}

	rect = dirty
	rect.Y = y
	lastX := dirty.Right()
	t.hitRects = nil
	// What the rest of this pass is drawn from. The application's code run for a cell may sync the table or change its
	// columns, and going on would then draw, and compare the focused position against, what they were before, so the
	// pass is left to a redraw instead.
	cache := t.rowCache
	columns := slices.Clone(t.Columns)
	for r := startRow; r < endBeforeRow && rect.Y < lastY; r++ {
		rect.X = x
		rect.Height = t.rowCache[r].height
		for c := firstCol; c < len(t.Columns) && rect.X < lastX; c++ {
			rect.Width = t.Columns[c].Current
			cellRect := rect.Inset(t.Padding)
			row := t.rowCache[r].row
			if t.Columns[c].ID == t.HierarchyColumnID {
				if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
					if row.CanHaveChildren() {
						const disclosureIndent = 2
						disclosureSize := min(hierarchyIndent, t.MinimumRowHeight) - disclosureIndent*2
						canvas.Save()
						left := cellRect.X + hierarchyIndent*float32(t.rowCache[r].depth) + disclosureIndent
						top := cellRect.Y + (t.MinimumRowHeight-disclosureSize)/2
						// A hierarchical filter shows every container it kept as open, whatever the container's own
						// open state, so the disclosure triangle is drawn open and is not offered for toggling.
						if !t.hierarchicalFilter {
							t.hitRects = append(t.hitRects,
								t.newTableHitRect(geom.NewRect(left, top, disclosureSize, disclosureSize), row))
						}
						canvas.Translate(geom.NewPoint(left, top))
						if t.isRowDisclosed(row) {
							offset := disclosureSize / 2
							offsetPt := geom.NewPoint(offset, offset)
							canvas.Translate(offsetPt)
							canvas.Rotate(90)
							canvas.Translate(offsetPt.Neg())
						}
						// The disclosure triangle is the only part of the cell the table draws itself, so the cell's
						// foreground ink is only needed here; cellFor() obtains its own copy for the cell.
						fg, _, _, _, _ := t.cellParams(r, c)
						chevronPaint := fg.Paint(canvas, cellRect, paintstyle.Fill)
						if t.IsFilterContextRow(row) {
							// The row is only there to show where the rows that passed the filter sit, so its
							// disclosure triangle is dimmed the way a disabled control is, for the row's cells to
							// match if they choose to.
							chevronPaint.addColorFilter(Grayscale30Filter())
						}
						CircledChevronRightSVG.DrawInRectPreservingAspectRatio(canvas,
							geom.NewRect(0, 0, disclosureSize, disclosureSize), nil, chevronPaint)
						canvas.Restore()
					}
					indent := hierarchyIndent*float32(t.rowCache[r].depth+1) + t.Padding.Left
					cellRect.X += indent
					cellRect.Width -= indent
				}
			}
			cell := t.cellFor(row, r, c)
			if t.rowCacheReplaced(cache) || t.columnsChanged(columns) {
				t.MarkForRedraw()
				return
			}
			if t.focusedCell != nil && r == t.focusedCellRowIndex && c == t.focusedCellColumn && cell != t.focusedCell {
				// The row presents a different panel at the focused position now, which happens when it creates a new
				// editor on each call rather than memoizing one, or when it swaps the editor out for something else.
				// The panel we are holding the focus for is no longer part of what the user sees, so end the editing
				// session rather than let an invisible widget go on eating the keystrokes.
				t.releaseFocusedCell(true)
			}
			t.installCell(cell, cellRect)
			canvas.Save()
			canvas.Translate(cellRect.Point)
			cellRect.X = 0
			cellRect.Y = 0
			cell.Draw(canvas, cellRect)
			t.uninstallCell(cell, r, c)
			canvas.Restore()
			if t.rowCacheReplaced(cache) || t.columnsChanged(columns) {
				t.MarkForRedraw()
				return
			}
			rect.X += t.Columns[c].Current
			if t.ShowColumnDivider && (t.ShowLastColumnDivider || c < len(t.Columns)-1) {
				rect.X++
			}
		}
		rect.Y += t.rowCache[r].height
		if t.ShowRowDivider {
			rect.Y++
		}
	}

	// The cell cursor is drawn as a ring along the edges of the cell it is on, after the cells so that a cell whose
	// content paints its own background — a Field, a check box, a banded custom cell — cannot cover it. The ring runs
	// through the cell's padding, just inside the dividers, where nothing else is drawn, so it frames the content
	// rather than being painted across it. The row beneath it is always one of the selected rows, so the ring is
	// drawn in the ink that row's content is drawn in: the selection ink itself would be the ring's own background
	// and would not be seen at all.
	if cursorRow, cursorCol := t.leadCell(); cursorCol >= 0 {
		if ring, ok := t.cellCursorRing(cursorRow, cursorCol); ok && ring.Intersects(dirty) {
			ink := t.OnSelectionInk
			if !focused {
				ink = t.OnInactiveSelectionInk
			}
			paint := ink.Paint(canvas, ring, paintstyle.Stroke)
			paint.SetStrokeWidth(cellCursorRingWidth)
			canvas.DrawRoundedRect(ring, geom.NewUniformSize(cellCursorRingWidth), paint)
		}
	}
}

// cellCursorRingWidth is the stroke width of the ring DefaultDraw draws around the cell the cursor is on.
const cellCursorRingWidth = 2

// cellCursorRing returns the rect the cell cursor's ring is stroked along: the cell's full extent between its
// dividers, pulled in by half the stroke so the whole of the stroke lands inside the cell, rather than CellFrame's
// padded content area, which the cell's own content would cover. Reports false if this view does not show the row. The
// column must be in range.
func (t *Table[T]) cellCursorRing(row, col int) (geom.Rect, bool) {
	y, ok := t.rowTop(row)
	if !ok {
		return geom.Rect{}, false
	}
	return geom.NewRect(t.columnLeft(col), y, t.Columns[col].Current, t.rowCache[row].height).
		Inset(geom.NewUniformInsets(cellCursorRingWidth / 2)), true
}

// cellParams returns what a row is told about the cell at the given position: the inks to draw it with and the state
// those inks reflect. The cell holding the keyboard focus is handed the row's plain inks even when its row is selected,
// so that it stands out from the rest of the row as the cell being edited, and so that a Field's own text selection,
// which is drawn with the same ink as a selected row, stays visible within it. The row is still reported as selected,
// since it is.
func (t *Table[T]) cellParams(row, col int) (fg, bg Ink, selected, indirectlySelected, focused bool) {
	focused = t.hasFocus()
	selected = t.IsRowSelected(row)
	indirectlySelected = !selected && t.IsRowOrAnyParentSelected(row)
	editing := t.focusedCell != nil && row == t.focusedCellRowIndex && col == t.focusedCellColumn
	switch {
	case !editing && selected && focused:
		fg = t.OnSelectionInk
		bg = t.SelectionInk
	case !editing && selected:
		fg = t.OnInactiveSelectionInk
		bg = t.InactiveSelectionInk
	case !editing && indirectlySelected && focused:
		fg = t.OnIndirectSelectionInk
		bg = t.IndirectSelectionInk
	case !editing && indirectlySelected:
		fg = t.OnInactiveIndirectSelectionInk
		bg = t.InactiveIndirectSelectionInk
	case row%2 == 1:
		fg = t.OnBandingInk
		bg = t.BandingInk
	default:
		fg = t.OnBackgroundInk
		bg = t.BackgroundInk
	}
	return fg, bg, selected, indirectlySelected, focused
}

func (t *Table[T]) cell(row, col int) *Panel {
	return t.cellFor(t.rowCache[row].row, row, col)
}

// panelContains returns true if p is ancestor or one of its descendants. This walks the parent pointers directly
// rather than using Panel.AncestorIsOrSelf(), since that compares the panels' Self fields, which are both nil for a
// bare panel that was never given one and would then report a match between two unrelated panels.
func panelContains(ancestor, p *Panel) bool {
	for ; p != nil; p = p.parent {
		if p == ancestor {
			return true
		}
	}
	return false
}

// hasFocus returns true if one of the table's views or the cell that is currently holding the keyboard focus has it.
func (t *Table[T]) hasFocus() bool {
	wnd := t.anyWindow()
	if wnd == nil || !wnd.Focused() {
		return false
	}
	focus := wnd.CurrentFocus()
	return focus == t.AsPanel() || t.isView(focus) || (t.focusedCell != nil && panelContains(t.focusedCell, focus))
}

// adoptCellIfFocused makes cell the table's focused cell if the window's keyboard focus currently lies within it. Cells
// are acquired fresh from the row on every call, so a row that wraps a memoized editor in a newly created panel each
// time hands back a different cell on each call, and AddChild() will have moved the editor into that newest wrapper.
// The newest wrapper must therefore be adopted the moment it is acquired, no matter which code path asked for it,
// because otherwise the focused editor is left hanging off a panel with no window and the next call to Window.Focus()
// takes the focus away from it.
//
// The window's raw focus pointer is consulted here deliberately, rather than Window.CurrentFocus(). CurrentFocus()
// reports nil whenever the focused panel can't find its window, and that is precisely the state a focused editor is in
// at this point when its row has just moved it into a wrapper that hasn't been attached to the table yet. Adopting the
// wrapper is what reattaches it, so asking CurrentFocus() first would refuse the adoption in the one case it exists
// for. For the same reason the window is whichever window of a view has its focus within the cell, since this view may
// be in another window or in none, and the cell is attached to a view of that window (see cellHostIn).
//
// A focused cell holding another window's focus is released first, its view taking that focus back unless it is already
// on its way elsewhere (see Window.loseFocus), since detaching the cell would leave that focus on a panel cut off from
// its window.
func (t *Table[T]) adoptCellIfFocused(cell *Panel, rowData T, row, col int) {
	if cell == t.focusedCell {
		return
	}
	wnd := t.focusWindowWithin(cell)
	if wnd == nil {
		return
	}
	if t.focusedCell != nil {
		if other := t.focusWindowWithin(t.focusedCell); other != nil && other != wnd {
			t.releaseFocusedCell(other.focus != other.focusLeaving)
			// The LostFocusCallback this runs may have adopted a cell or moved the focus out of this one.
			if t.focusedCell != nil {
				return
			}
			if wnd = t.focusWindowWithin(cell); wnd == nil {
				return
			}
		}
	}
	host := t.cellHostIn(row, wnd)
	if t.focusedCell != nil && t.isView(t.focusedCell.parent) {
		t.focusedCell.parent = nil
	}
	t.focusedCell = cell
	t.focusedCellRow = rowData
	t.focusedCellRowIndex = row
	t.focusedCellColumn = col
	cell.parent = host.AsPanel()
	// The cell cursor follows the editing session, however it was started — a click into a Field, FocusCell, a Tab from
	// the cell before it — so that Return or Escape from the editor hands the focus back to the table with the person
	// standing on the cell they were just working in, one Escape away from the row. A cursor cannot exist without a
	// selected row beneath it, so a row that was not selected becomes the whole of the selection, which is exactly what
	// SetLeadCell does for the same move made from code: the person has gone into a cell of this row, and leaving the
	// selection where it was would strand the ring and the cursor on some other row and hand Escape back to a cell
	// nobody is standing in. The selection is made the way the accessibility actions make it, so the application hears
	// of the change only when the selection really changed — a row that builds a fresh wrapper on every call arrives
	// here over and over for as long as the editing lasts, and by then the row is already the whole of the selection.
	id := rowData.ID()
	if t.selMap[id] {
		t.setLead(id)
		t.setLeadColumn(col)
	} else {
		t.axSelectOnly(id, col)
	}
}

// cellFor returns the cell panel for the given row data and position. Every place that asks a row for one of its cells
// funnels through here so that the adoption of a focused cell can't be missed.
func (t *Table[T]) cellFor(rowData T, row, col int) *Panel {
	fg, bg, selected, indirectlySelected, focused := t.cellParams(row, col)
	cell := rowData.ColumnCell(row, col, fg, bg, selected, indirectlySelected, focused).AsPanel()
	t.adoptCellIfFocused(cell, rowData, row, col)
	return cell
}

// releaseFocusedCell stops tracking the focused cell. If 'refocus' is true, the view hosting the cell takes the
// keyboard focus back, or, when the host is not in a window, the view cellHostIn picks in the window whose focus the
// cell holds, if there is one, which is what triggers the cell widget's LostFocusCallback; that is also the right thing
// to do when the view isn't focusable or is disabled, since the focus is then simply removed, which fires the callback
// just the same. The order here matters. The tracking fields are cleared first so that a LostFocusCallback which turns
// around and calls back into the table (committing an edit with a SyncToModel(), for example) doesn't re-enter this
// with a half-cleared state. The cell is detached last so that a MarkForRedraw() from that same callback can still
// find the window by walking up the parent chain. The guard covers an application that re-parented the panel elsewhere
// in the meantime.
func (t *Table[T]) releaseFocusedCell(refocus bool) {
	cell := t.focusedCell
	if cell == nil {
		return
	}
	host := t.focusedCellHost()
	row := t.focusedCellRowIndex
	var zero T
	t.focusedCell = nil
	t.focusedCellRow = zero
	t.focusedCellRowIndex = -1
	t.focusedCellColumn = -1
	if refocus {
		if host == nil || host.Window() == nil {
			host = nil
			if wnd := t.focusWindowWithin(cell); wnd != nil {
				host = t.cellHostIn(row, wnd)
			}
		}
		if host != nil {
			host.RequestFocusWithoutScroll()
		}
	}
	if t.isView(cell.parent) {
		cell.parent = nil
	}
}

// validateFocusedCell checks that the focused cell still holds the keyboard focus and still has a row and column to
// live in, releasing it if not, and otherwise moving it to the view showing its row in the window whose focus it holds
// and bringing its frame up to date there; while no view of that window shows the row, it is left as it is. Rather than
// consuming the table's public FocusChangeInHierarchyCallback, which belongs to the application, the state is validated
// lazily like this from the paths that are about to rely on it: drawing, mouse handling and the model syncs.
func (t *Table[T]) validateFocusedCell() {
	cell := t.focusedCell
	if cell == nil {
		return
	}
	row := t.focusedCellRowIndex
	if row < 0 || row >= len(t.rowCache) || t.rowCache[row].row.ID() != t.focusedCellRow.ID() {
		// The row cache was rebuilt underneath us, so fall back to locating the row by its ID.
		row = t.RowToIndex(t.focusedCellRow)
	}
	// The cell moves to the view of its window now showing its row before the window is asked where the focus is,
	// since a cell left in a view that has been taken out of the window cannot reach it. A view of another window is
	// passed over, since the cell would then be cut off from the window whose focus it holds.
	host := t.focusedCellHost()
	wnd := t.focusWindowWithin(cell)
	if wnd == nil && host != nil {
		wnd = host.Window()
	}
	if wnd == nil {
		if wnd = t.anyWindow(); wnd == nil {
			return
		}
	}
	var claimant *Table[T]
	if row != -1 {
		if claimant = t.claimingViewIn(row, wnd, false); claimant != nil && host != nil && claimant != host {
			cell.parent = claimant.AsPanel()
			host = claimant
		}
	}
	// A cell whose LostFocusCallback is running still holds the focus, but the focus is on its way to wherever the move
	// that runs the callback is taking it, so it is not the table's to take back: see Window.loseFocus.
	focus := wnd.CurrentFocus()
	if claimant == nil && row != -1 {
		// No view of the window shows the row, for now while the views are given their new ranges or for as long as
		// only another window does, and the view the cell is in may have been taken out of the window, so the raw focus
		// pointer says whether it still holds the focus.
		focus = wnd.focus
	}
	inside := panelContains(cell, focus) && focus != wnd.focusLeaving
	col := t.focusedCellColumn
	if !inside || row == -1 || col < 0 || col >= len(t.Columns) {
		// Only ask for the focus back if it is still ours to give away; if it has already moved on to another panel,
		// yanking it back would be wrong.
		t.releaseFocusedCell(inside)
		return
	}
	t.focusedCellRowIndex = row
	if claimant != nil {
		t.setCellFrame(cell, claimant.CellFrame(row, col))
	}
}

// setCellFrame positions a cell and brings its layout up to date without letting either step propagate up into the
// table. installCell() has always done both before attaching the cell for this reason: SetFrameRect() marks the panel
// for redraw and notifies the ancestors' FrameChangeInChildHierarchyCallback when the frame changes, and
// ValidateLayout() marks it for redraw whenever it actually lays something out. A cell that is merely being positioned
// as part of drawing the table must not schedule yet another draw, and a row that builds a fresh wrapper panel on each
// ColumnCell() call always hands back one that needs to be laid out, so an attached cell would mark the window for
// redraw on every single draw and the table would never stop drawing. The focused cell, and a freshly created wrapper
// that was adopted the moment the row handed it back, are already attached by the time they get here, so the parent is
// unhooked for the duration of the call.
func (t *Table[T]) setCellFrame(cell *Panel, frame geom.Rect) {
	parent := cell.parent
	cell.parent = nil
	cell.SetFrameRect(frame)
	cell.ValidateLayout()
	cell.parent = parent
}

func (t *Table[T]) installCell(cell *Panel, frame geom.Rect) {
	t.setCellFrame(cell, frame)
	cell.parent = t.AsPanel()
}

// axHoldsCells implements axCellHolder.
func (t *Table[T]) axHoldsCells() {}

// uninstallCell detaches a cell that installCell() attached, with one exception. The cell is first offered the chance
// to become the focused cell, since a widget inside it may have taken the keyboard focus while handling the event that
// was just forwarded to it, and the cell that ends up holding the focus is then left attached to the table, in a view
// of the window whose focus it holds: a view of another window that drew it or passed it an event hands it back, at its
// frame there (see cellHostIn).
func (t *Table[T]) uninstallCell(cell *Panel, row, col int) {
	if row >= 0 && row < len(t.rowCache) && col >= 0 && col < len(t.Columns) {
		t.adoptCellIfFocused(cell, t.rowCache[row].row, row, col)
	}
	if cell != t.focusedCell {
		cell.parent = nil
	} else if wnd := t.focusWindowWithin(cell); wnd != nil && cell.Window() != wnd {
		host := t.cellHostIn(row, wnd)
		cell.parent = host.AsPanel()
		if frame := host.CellFrame(row, col); !frame.Empty() {
			t.setCellFrame(cell, frame)
		}
	}
}

// RowHeights returns the heights of each row.
func (t *Table[T]) RowHeights() []float32 {
	heights := make([]float32, len(t.rowCache))
	for i := range t.rowCache {
		heights[i] = t.rowCache[i].height
	}
	return heights
}

// OverRow returns the index of the row that the y coordinate is over, or -1 if it isn't over any row this view shows.
func (t *Table[T]) OverRow(y float32) int {
	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}
	first, last := t.CurrentDrawRowRange()
	end := insets.Top
	for i := first; i < last; i++ {
		start := end
		end += t.rowCache[i].height
		if t.ShowRowDivider {
			end++
		}
		if y >= start && y < end {
			return i
		}
	}
	return -1
}

// OverColumn returns the column index that the x coordinate is over, or -1 if it isn't over any column.
func (t *Table[T]) OverColumn(x float32) int {
	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}
	end := insets.Left + t.leadingColumnDividerWidth()
	for i := range t.Columns {
		start := end
		end += t.Columns[i].Current
		if t.ShowColumnDivider {
			end++
		}
		if x >= start && x < end {
			return i
		}
	}
	return -1
}

// OverColumnDivider returns the column index of the column divider that the x coordinate is over, or -1 if it isn't
// over any column divider. The last column's right edge is also considered a resizable divider.
func (t *Table[T]) OverColumnDivider(x float32) int {
	if len(t.Columns) == 0 {
		return -1
	}
	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}
	pos := insets.Left + t.leadingColumnDividerWidth()
	for i := range t.Columns {
		pos += t.Columns[i].Current
		if t.ShowColumnDivider {
			pos++
		}
		if xmath.Abs(pos-x) < t.ColumnResizeSlop {
			return i
		}
	}
	return -1
}

// CellWidth returns the current width of a given cell.
func (t *Table[T]) CellWidth(row, col int) float32 {
	if row < 0 || col < 0 || row >= len(t.rowCache) || col >= len(t.Columns) {
		return 0
	}
	width := t.Columns[col].Current - (t.Padding.Left + t.Padding.Right)
	if t.Columns[col].ID == t.HierarchyColumnID {
		if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
			width -= hierarchyIndent*float32(t.rowCache[row].depth+1) + t.Padding.Left
		}
	}
	return width
}

// ColumnEdges returns the x-coordinates of the left and right sides of the column.
func (t *Table[T]) ColumnEdges(col int) (left, right float32) {
	if col < 0 || col >= len(t.Columns) {
		return 0, 0
	}
	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}
	left = insets.Left + t.leadingColumnDividerWidth()
	for c := range col {
		left += t.Columns[c].Current
		if t.ShowColumnDivider {
			left++
		}
	}
	right = left + t.Columns[col].Current
	left += t.Padding.Left
	right -= t.Padding.Right
	if t.Columns[col].ID == t.HierarchyColumnID {
		if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
			left += hierarchyIndent + t.Padding.Left
		}
	}
	if right < left {
		right = left
	}
	return left, right
}

// CellFrame returns the frame of the given cell, or an empty rect if this view does not show its row.
func (t *Table[T]) CellFrame(row, col int) geom.Rect {
	if col < 0 || col >= len(t.Columns) {
		return geom.Rect{}
	}
	y, ok := t.rowTop(row)
	if !ok {
		return geom.Rect{}
	}
	return t.cellFrameAtY(row, col, y)
}

// cellFrameAtY returns the frame of the given cell, given the y coordinate of the top of its row. Walking the rows
// before a row is the expensive half of finding a cell, so a caller that is already walking the rows in order — the
// accessibility snapshot describing the visible ones — hands in the y it has instead of paying for it again. The row
// and column must be in range.
func (t *Table[T]) cellFrameAtY(row, col int, y float32) geom.Rect {
	rect := geom.NewRect(t.columnLeft(col), y, t.Columns[col].Current, t.rowCache[row].height).Inset(t.Padding)
	if t.Columns[col].ID == t.HierarchyColumnID {
		if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
			indent := hierarchyIndent*float32(t.rowCache[row].depth+1) + t.Padding.Left
			rect.X += indent
			rect.Width -= indent
			if rect.Width < 1 {
				rect.Width = 1
			}
		}
	}
	return rect
}

// RowFrame returns the frame of the row, or an empty rect if this view does not show it.
func (t *Table[T]) RowFrame(row int) geom.Rect {
	y, ok := t.rowTop(row)
	if !ok {
		return geom.Rect{}
	}
	rect := t.ContentRect(false)
	rect.Y = y
	rect.Height = t.rowCache[row].height
	return rect
}

func (t *Table[T]) newTableHitRect(rect geom.Rect, row T) tableHitRect {
	return tableHitRect{
		Rect: rect,
		handler: func() {
			open := !row.IsOpen()
			row.SetOpen(open)
			t.SyncToModel()
			if !open {
				t.PruneSelectionOfUndisclosedNodes()
			}
		},
	}
}

// DefaultFocusGained provides the default focus gained handling.
func (t *Table[T]) DefaultFocusGained() {
	if !t.noScrollOnFocus {
		switch {
		case t.interactionRow != -1:
			t.ScrollRowIntoView(t.rowIndexSince(t.interactionRowID, t.interactionRow))
		case t.lastMouseMotionRow != -1:
			t.ScrollRowIntoView(t.rowIndexSince(t.lastMouseMotionRowID, t.lastMouseMotionRow))
		default:
			t.ScrollIntoView()
		}
	}
	t.MarkForRedraw()
}

// DefaultUpdateCursorCallback provides the default cursor update handling.
func (t *Table[T]) DefaultUpdateCursorCallback(where geom.Point) *Cursor {
	if !t.PreventUserColumnResize {
		if over := t.OverColumnDivider(where.X); over != -1 {
			if t.Columns[over].resizable() {
				return ResizeHorizontalCursor()
			}
		}
	}
	if row := t.OverRow(where.Y); row != -1 {
		if col := t.OverColumn(where.X); col != -1 {
			id := t.rowCache[row].row.ID()
			cell := t.cell(row, col)
			if cell.HasInSelfOrDescendants(func(p *Panel) bool { return p.UpdateCursorCallback != nil }) {
				var cursor *Cursor
				rect := t.CellFrame(row, col)
				t.installCell(cell, rect)
				where = where.Sub(rect.Point)
				target := cell.PanelAt(where)
				for target != t.AsPanel() {
					if target.UpdateCursorCallback == nil {
						target = target.parent
					} else {
						SafeCall(func() { cursor = target.UpdateCursorCallback(cell.PointTo(where, target)) })
						break
					}
				}
				t.uninstallCellForRow(cell, id, col)
				return cursor
			}
		}
	}
	return nil
}

// DefaultUpdateTooltipCallback provides the default tooltip update handling. The tooltip of the cell the pointer is
// over is handed to the window through Panel.borrowedTooltip rather than through the table's own Tooltip: the cell is
// not a panel of the table's, so what it has to say is not the table's to keep, and a description of the table built
// while the borrowed tooltip sat in Tooltip would be a description of one of its cells.
func (t *Table[T]) DefaultUpdateTooltipCallback(where geom.Point, avoid geom.Rect) geom.Rect {
	if row := t.OverRow(where.Y); row != -1 {
		if col := t.OverColumn(where.X); col != -1 {
			id := t.rowCache[row].row.ID()
			cell := t.cell(row, col)
			if cell.HasInSelfOrDescendants(func(p *Panel) bool { return p.UpdateTooltipCallback != nil || p.Tooltip != nil }) {
				rect := t.CellFrame(row, col)
				t.installCell(cell, rect)
				where = where.Sub(rect.Point)
				t.borrowedTooltip = nil
				t.TooltipImmediate = false
				// The panels from the one under the pointer up to the cell are gathered before any callback runs, since
				// a callback may move them, even the cell into another view of the table; see adoptCellIfFocused.
				var targets []*Panel
				for p := cell.PanelAt(where); p != t.AsPanel(); p = p.parent {
					targets = append(targets, p)
				}
				for _, target := range targets {
					avoid = target.RectToRoot(target.ContentRect(true)).Align()
					if target.UpdateTooltipCallback != nil {
						SafeCall(func() { avoid = target.UpdateTooltipCallback(cell.PointTo(where, target), avoid) })
					}
					if target.Tooltip != nil {
						t.borrowedTooltip = target.Tooltip
						t.TooltipImmediate = target.TooltipImmediate
						break
					}
				}
				t.uninstallCellForRow(cell, id, col)
				return avoid
			}
		}
	}
	t.borrowedTooltip = nil
	return geom.Rect{}
}

// DefaultMouseEnter provides the default mouse enter handling.
func (t *Table[T]) DefaultMouseEnter(where geom.Point, mods mod.Modifiers) bool {
	row := t.OverRow(where.Y)
	col := t.OverColumn(where.X)
	var id tid.TID
	if row != -1 {
		id = t.rowCache[row].row.ID()
	}
	// The rows may have changed since the pointer came to the cell it was over, so that cell is told apart by its row's
	// ID rather than by its index.
	if t.lastMouseMotionRowID != id || t.lastMouseMotionColumn != col {
		t.DefaultMouseExit()
		// The exit may have changed the rows or the columns, so what the pointer is over is looked up again.
		if row, col = t.OverRow(where.Y), t.OverColumn(where.X); row != -1 {
			id = t.rowCache[row].row.ID()
		} else {
			id = ""
		}
	}
	t.lastMouseMotionRow = row
	t.lastMouseMotionRowID = id
	t.lastMouseMotionColumn = col
	if row != -1 && col != -1 {
		cell := t.cell(row, col)
		rect := t.CellFrame(row, col)
		t.installCell(cell, rect)
		where = where.Sub(rect.Point)
		target := cell.PanelAt(where)
		if last := t.lastMouseEnterCellPanel; last != nil && target != last {
			// The pointer has moved on to another panel within the cell it was over, which is installed already, so
			// the exit is delivered here: DefaultMouseExit would install the cell itself and detach it again before
			// the enter.
			t.borrowedTooltip = nil
			if last.MouseExitCallback != nil {
				SafeCall(func() { last.MouseExitCallback() })
			}
		}
		if target.MouseEnterCallback != nil {
			SafeCall(func() { target.MouseEnterCallback(cell.PointTo(where, target), mods) })
		}
		t.uninstallCellForRow(cell, id, col)
		t.lastMouseEnterCellPanel = target
	}
	return true
}

// DefaultMouseMove provides the default mouse move handling. The move goes to the cell the pointer entered, and to none
// once a callback the enter ran has changed the rows or columns so that the pointer is no longer over that cell.
func (t *Table[T]) DefaultMouseMove(where geom.Point, mods mod.Modifiers) bool {
	t.DefaultMouseEnter(where, mods)
	if t.lastMouseEnterCellPanel != nil {
		row := t.OverRow(where.Y)
		col := t.OverColumn(where.X)
		id := t.lastMouseMotionRowID
		if row == -1 || col != t.lastMouseMotionColumn || t.rowCache[row].row.ID() != id {
			return true
		}
		cell := t.cell(row, col)
		rect := t.CellFrame(row, col)
		t.installCell(cell, rect)
		where = where.Sub(rect.Point)
		if target := cell.PanelAt(where); target.MouseMoveCallback != nil {
			SafeCall(func() { target.MouseMoveCallback(cell.PointTo(where, target), mods) })
		}
		t.uninstallCellForRow(cell, id, col)
	}
	return true
}

// DefaultMouseExit provides the default mouse exit handling. The tooltip borrowed from the cell the pointer was over
// is given up here as well: the window asks for a tooltip only while the pointer is within the table, so nothing would
// otherwise take back what was borrowed once the pointer had left, and the table would go on holding the cell's
// tooltip panel alive until the pointer next passed over a cell.
func (t *Table[T]) DefaultMouseExit() bool {
	t.borrowedTooltip = nil
	if t.lastMouseEnterCellPanel != nil && t.lastMouseEnterCellPanel.MouseExitCallback != nil &&
		t.lastMouseMotionRow >= 0 && t.lastMouseMotionColumn >= 0 && t.lastMouseMotionColumn < len(t.Columns) {
		// The rows may have changed since the pointer entered the cell, so its row is looked up again by its ID. Once
		// the row is gone, the panel is told with no cell installed, as a window tells a panel taken out of it.
		// Otherwise the cell is installed in the view of this window showing its row, which is another one when the row
		// has left this view's range since the pointer entered it, or in this one when no view there shows the row now.
		id, col := t.lastMouseMotionRowID, t.lastMouseMotionColumn
		if row := t.rowIndexSince(id, t.lastMouseMotionRow); row < 0 {
			SafeCall(func() { t.lastMouseEnterCellPanel.MouseExitCallback() })
		} else {
			v := t.claimingViewIn(row, t.Window(), false)
			if v == nil {
				v = t
			}
			cell := t.cell(row, col)
			v.installCell(cell, v.CellFrame(row, col))
			SafeCall(func() { t.lastMouseEnterCellPanel.MouseExitCallback() })
			v.uninstallCellForRow(cell, id, col)
		}
	}
	t.lastMouseEnterCellPanel = nil
	t.lastMouseMotionRow = -1
	t.lastMouseMotionRowID = ""
	t.lastMouseMotionColumn = -1
	return true
}

// DefaultMouseDown provides the default mouse down handling.
func (t *Table[T]) DefaultMouseDown(where geom.Point, button, clickCount int, mods mod.Modifiers) bool {
	t.validateFocusedCell()
	row := t.OverRow(where.Y)
	col := t.OverColumn(where.X)
	inFocusedCell := t.focusedCell != nil && row == t.focusedCellRowIndex && col == t.focusedCellColumn
	if inFocusedCell && t.focusedCell.Window() != t.Window() {
		// The cell holds the focus of another window, which would go on pointing at it once it took this window's as
		// well, so the editing there ends first, with the view it is in taking that window's focus back.
		t.releaseFocusedCell(true)
		inFocusedCell = false
	}
	if !inFocusedCell {
		// Don't take the focus away from a cell that already has it when the press lands inside that same cell.
		// Bouncing the focus out to the table and back again would make the cell's widget treat this as the click that
		// first gave it the focus, so a Field would select all of its text instead of just moving the caret to the
		// spot that was clicked.
		t.RequestFocusWithoutScroll()
		// The panel that lost the focus may have changed the rows (a Field committing on losing it may remove or
		// re-sort them), so the row and column under the press are looked up again, as ContextMenuPressed and
		// contextMenuOwnerWithin look theirs up only after the focus has moved.
		row = t.OverRow(where.Y)
		col = t.OverColumn(where.X)
	}
	t.wasDragged = false
	t.dividerDrag = false
	t.lastSel = ""
	t.pressedHitRect = geom.Rect{}

	t.interactionRow = -1
	t.interactionColumn = -1
	if button == ButtonLeft {
		if !t.PreventUserColumnResize {
			if over := t.OverColumnDivider(where.X); over != -1 {
				if t.Columns[over].resizable() {
					if clickCount == 2 {
						t.SizeColumnToFit(over, true)
						t.MarkForRedraw()
						t.Window().UpdateCursorNow()
						return true
					}
					t.interactionColumn = over
					t.columnResizeStart = where.X
					t.columnResizeBase = t.Columns[over].Current
					t.columnResizeOverhead = t.Padding.Left + t.Padding.Right
					if t.Columns[over].ID == t.HierarchyColumnID {
						if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
							depth := 0
							for _, cache := range t.rowCache {
								if depth < cache.depth {
									depth = cache.depth
								}
							}
							t.columnResizeOverhead += t.Padding.Left + hierarchyIndent*float32(depth+1)
						}
					}
					return true
				}
			}
		}
		for _, one := range t.hitRects {
			if where.In(one.Rect) {
				t.pressedHitRect = one.Rect
				return true
			}
		}
	}
	if row != -1 {
		id := t.rowCache[row].row.ID()
		if col != -1 {
			cell := t.cell(row, col)
			if cell.HasInSelfOrDescendants(func(p *Panel) bool { return p.MouseDownCallback != nil }) {
				t.interactionRow = row
				t.interactionRowID = id
				t.interactionColumn = col
				rect := t.CellFrame(row, col)
				t.installCell(cell, rect)
				where = where.Sub(rect.Point)
				stop := false
				if target := cell.PanelAt(where); target.MouseDownCallback != nil {
					t.lastMouseDownCellPanel = target
					SafeCall(func() {
						stop = target.MouseDownCallback(cell.PointTo(where, target), button, clickCount, mods)
					})
				}
				t.uninstallCellForRow(cell, id, col)
				if stop {
					return stop
				}
			}
		}
		// The cell's MouseDownCallback, or a commit set off by the focus moving into the cell, may have changed the
		// rows, so the pressed row is looked up again, and a press on a row that is gone leaves the selection alone.
		if row = t.rowIndexSince(id, row); row < 0 {
			return true
		}
		// Every branch below acts on the selection, including the one that only notes the row for the mouse up to
		// settle, so the row the person is on is this one whichever way the press is modified.
		t.setLead(id)
		// The mouse works at row level: clicking a cell puts the person on the row it belongs to rather than into the
		// cells of it. A click into a widget the cell holds is the exception, since it focuses that widget, as it
		// always has: that selects the row and moves the cursor onto the cell being worked in, which is where Escape
		// from the editor leaves the person. See adoptCellIfFocused.
		t.setLeadColumn(-1)
		switch {
		case mods&mod.Shift != 0: // Extend selection from anchor
			selAnchorIndex := -1
			if t.selAnchor != "" {
				for i, c := range t.rowCache {
					if c.row.ID() == t.selAnchor {
						selAnchorIndex = i
						break
					}
				}
			}
			if selAnchorIndex != -1 {
				last := max(selAnchorIndex, row)
				for i := min(selAnchorIndex, row); i <= last; i++ {
					t.selMap[t.rowCache[i].row.ID()] = true
				}
				t.notifyOfSelectionChange()
			} else if !t.selMap[id] { // No anchor, so behave like a regular click
				t.selMap = make(map[tid.TID]bool)
				t.selMap[id] = true
				t.selAnchor = id
				t.notifyOfSelectionChange()
			}
		case mods.DiscontiguousSelectionDown(): // Toggle single row
			if t.selMap[id] {
				delete(t.selMap, id)
			} else {
				t.selMap[id] = true
			}
			t.notifyOfSelectionChange()
		case t.selMap[id]:
			// Only a left press is noted for the mouse up, which narrows the selection to this row on a click; any
			// other button leaves the selection alone, as a right-click on a table with a contextual menu does.
			if button == ButtonLeft {
				t.lastSel = id
			}
		default: // If not already selected, replace selection with current row and make it the anchor
			t.selMap = make(map[tid.TID]bool)
			t.selMap[id] = true
			t.selAnchor = id
			t.notifyOfSelectionChange()
		}
		t.MarkForRedraw()
		if button == ButtonLeft && clickCount == 2 && t.DoubleClickCallback != nil && len(t.selMap) != 0 {
			SafeCall(t.DoubleClickCallback)
		}
	}
	return true
}

func (t *Table[T]) notifyOfSelectionChange() {
	SafeCall(t.SelectionChangedCallback)
}

// DefaultMouseDrag provides the default mouse drag handling.
func (t *Table[T]) DefaultMouseDrag(where geom.Point, button int, mods mod.Modifiers) bool {
	t.wasDragged = true
	stop := false
	if t.interactionColumn != -1 {
		if t.interactionRow == -1 {
			if button == ButtonLeft && !t.PreventUserColumnResize {
				width := t.columnResizeBase + where.X - t.columnResizeStart
				if width < t.columnResizeOverhead {
					width = t.columnResizeOverhead
				}
				minimum := t.Columns[t.interactionColumn].Minimum
				if minimum > 0 && width < minimum+t.columnResizeOverhead {
					width = minimum + t.columnResizeOverhead
				} else {
					maximum := t.Columns[t.interactionColumn].Maximum
					if maximum > 0 && width > maximum+t.columnResizeOverhead {
						width = maximum + t.columnResizeOverhead
					}
				}
				if t.Columns[t.interactionColumn].Current != width {
					t.Columns[t.interactionColumn].Current = width
					t.EventuallySyncToModel()
					t.MarkForRedraw()
					t.dividerDrag = true
				}
				stop = true
			}
		} else if t.lastMouseDownCellPanel != nil && t.lastMouseDownCellPanel.MouseDragCallback != nil {
			stop = t.forwardToPressedCell(where, func(target *Panel, pt geom.Point) bool {
				return target.MouseDragCallback(pt, button, mods)
			})
		}
	}
	return stop
}

// forwardToPressedCell hands an event of the gesture a press on a cell began to the panel the press went to, returning
// what deliver returns. The rows may have changed since the press, so the cell's row is looked up by its ID, and the
// cell is installed in this view or, once the row has left this view's range, in the view of this window now showing
// it, with where converted from this view's coordinates into the panel's. Nothing is delivered once no view there shows
// the row.
func (t *Table[T]) forwardToPressedCell(where geom.Point, deliver func(target *Panel, where geom.Point) bool) bool {
	target := t.lastMouseDownCellPanel
	col := t.interactionColumn
	if target == nil || t.interactionRow == -1 || col < 0 || col >= len(t.Columns) {
		return false
	}
	row := t.rowIndexSince(t.interactionRowID, t.interactionRow)
	if row < 0 {
		return false
	}
	t.interactionRow = row
	v := t
	y, ok := t.rowTop(row)
	if !ok {
		if v = t.rowViewIn(row, t.Window()); v == nil {
			return false
		}
		y, _ = v.rowTop(row)
		where = t.PointTo(where, v.AsPanel())
	}
	cell := t.cell(row, col)
	rect := v.cellFrameAtY(row, col, y)
	v.installCell(cell, rect)
	where = where.Sub(rect.Point)
	stop := false
	SafeCall(func() { stop = deliver(target, cell.PointTo(where, target)) })
	v.uninstallCellForRow(cell, t.interactionRowID, col)
	return stop
}

// DefaultMouseUp provides the default mouse up handling. A left click on a selected row narrows the selection to that
// row here, on the release, so that a drag that starts on it can carry the whole selection. SelectionChangedCallback
// hears of the narrowing once, and not at all when the row was already the whole selection. A release outside the table
// is not a click and leaves the selection alone: the release that ends a press for a contextual menu arrives outside
// every panel (see Window.endPressesForContextMenu), and the menu then acts on the selection the person made.
func (t *Table[T]) DefaultMouseUp(where geom.Point, button int, mods mod.Modifiers) bool {
	stop := false
	if !t.dividerDrag && button == ButtonLeft && !t.pressedHitRect.Empty() {
		// Only fire a hit rect's handler when the press began on that same hit rect, so that a gesture started
		// elsewhere (e.g. a row selection drag) releasing over a disclosure triangle does not toggle it.
		for _, one := range t.hitRects {
			if one.Rect == t.pressedHitRect && where.In(one.Rect) {
				one.handler()
				stop = true
				break
			}
		}
		t.pressedHitRect = geom.Rect{}
	}

	if !t.wasDragged && t.lastSel != "" && where.In(t.ContentRect(true)) {
		t.axSelectOnly(t.lastSel, -1)
	}

	if !stop && t.lastMouseDownCellPanel != nil && t.lastMouseDownCellPanel.MouseUpCallback != nil {
		stop = t.forwardToPressedCell(where, func(target *Panel, pt geom.Point) bool {
			return target.MouseUpCallback(pt, button, mods)
		})
	}
	t.lastMouseDownCellPanel = nil
	t.interactionRow = -1
	t.interactionColumn = -1
	return stop
}

// DefaultKeyDown provides the default key down handling. See the Table type comment for what the keys do at row level
// and at cell level.
func (t *Table[T]) DefaultKeyDown(keyCode KeyCode, mods mod.Modifiers, repeat bool) bool {
	t.validateFocusedCell()
	if t.focusedCell != nil {
		// The key bubbled up from a widget inside the focused cell, since that is the only way one can arrive here
		// while a cell holds the focus: the window dispatches keys by walking from the focus up the parent chain, and
		// the focused cell's chain runs through the table. The widget didn't want the key, but that doesn't make it
		// ours to act on -- running the row navigation or the Space-to-DoubleClickCallback shortcut below would move
		// the selection out from under something the user is editing -- so only the keys that mean "leave this cell"
		// are handled, and everything else is ignored. The focus goes back to the view the cell is in, which is not
		// this one when validateFocusedCell has just moved the cell to the view now showing its row.
		host := t.focusedCellHost()
		if host == nil {
			host = t
		}
		switch keyCode {
		case KeyTab:
			if mods&(mod.NonSticky&^mod.Shift) == 0 {
				if t.focusAdjacentCell(!mods.ShiftDown()) {
					return true
				}
				// There is no cell left to move to in that direction, so take the focus back and report the key as
				// unhandled. Window.keyPressed() then applies its own Tab fallback, which traverses from the window's
				// focus -- the view, now -- and lands on the panel just after or just before it, which is exactly what
				// a Tab from the view itself would have done.
				host.RequestFocusWithoutScroll()
			}
			return false
		case KeyReturn, KeyNumPadEnter, KeyEscape:
			// Taking the focus back ends the editing; the widget's LostFocusCallback fires from within SetFocus().
			host.RequestFocusWithoutScroll()
			return true
		default:
			return false
		}
	}
	// Where the person is standing, which decides what the horizontal keys, Home, End, Escape and the keys that act on
	// a cell mean. The column is -1 at row level, which is where a table with no cell cursor in it always is.
	leadRow, leadCol := t.leadCell()
	if leadCol >= 0 && t.cellCursorKeyDown(keyCode, mods, leadRow, leadCol) {
		return true
	}
	if IsControlAction(keyCode, mods) {
		if t.DoubleClickCallback != nil && len(t.selMap) != 0 {
			SafeCall(t.DoubleClickCallback)
		}
		return true
	}
	if !tableNavigationModifiersRecognized(keyCode, mods) {
		// A navigation key carrying a modifier the table gives no meaning to isn't navigation, so it isn't acted on.
		// The usual way one arrives here is as a menu shortcut -- a command bound to cmd+shift+up, say -- that the
		// menu declined because the command was disabled at the time; treating it as a plain arrow would move the
		// selection when the user expected nothing to happen. It is reported as unhandled rather than swallowed,
		// leaving it to anything above the table that does have a use for it.
		return false
	}
	switch keyCode {
	case KeyLeft:
		// The keys that open and close containers are left alone while any filter is applied, rather than changing
		// open states beneath the filter without anything to show for it. A hierarchical filter shows every container
		// it kept as open, whatever the container's own open state, and a flat one shows nothing beneath any row at
		// all; the disclosure triangle a person would click is drawn without a hit rect under the one and not drawn at
		// all under the other. This is the same refusal axSetRowOpen makes for the equivalent request from an
		// assistive technology, and it is what ApplyFilter's promise that no modifications to the row data are
		// performed requires.
		if !repeat && !t.IsFiltered() {
			// The selection is pruned without HasSelection, whose prune would report a change of its own ahead of the
			// one that closing the containers makes, so that the key reports one change.
			changed := t.pruneSelection()
			altered := false
			for _, row := range t.SelectedRows(false) {
				if mods.OptionDown() {
					if setOpenRecursively(row, false) {
						altered = true
					}
				} else if row.IsOpen() {
					row.SetOpen(false)
					altered = true
				}
			}
			if altered {
				t.SyncToModel()
				changed = t.pruneSelection() || changed
			}
			if changed {
				t.notifyOfSelectionChange()
			}
		}
	case KeyRight:
		// A Right that has no container to open moves the person into the cells of the row they are on, which is what
		// the treegrid pattern every screen reader's users know does: nothing further to open to the right means the
		// cells to the right. Opening a container is still what the key does whenever there is one to open, and the
		// recursive form never enters the cells, since a person holding option down is working on the hierarchy. What
		// the row had to open is worked out before anything is opened, so that the key that opened it does not then
		// step into it as well; and a key that opened some other selected row instead does not step in either, since
		// what the person saw happen was a container opening.
		intoCells := -1
		if !mods.OptionDown() && len(t.Columns) != 0 {
			if row := t.axCurrentRow(); row >= 0 && !t.rowOpensOnRight(row) {
				intoCells = row
			}
		}
		// Whether a container the person could see closed was opened, which is more than whether any open state
		// changed: a row that cannot have children is marked open along with the rest, and nothing shows for it.
		opened := false
		// Refused while a filter is applied, for the reasons given for KeyLeft above.
		if !repeat && !t.IsFiltered() && t.HasSelection() {
			altered := false
			for _, row := range t.SelectedRows(false) {
				if mods.OptionDown() {
					if setOpenRecursively(row, true) {
						altered = true
					}
				} else if !row.IsOpen() {
					if t.hasHierarchy && row.CanHaveChildren() {
						opened = true
					}
					row.SetOpen(true)
					altered = true
				}
			}
			if altered {
				t.SyncToModel()
			}
		}
		if intoCells >= 0 && !opened {
			t.setLeadColumn(0)
			t.ScrollRowCellIntoView(intoCells, 0)
		}
	// The vertical keys find the selected rows without HasSelection, whose prune would report a change of its own ahead
	// of the one arriveAtRow reports.
	case KeyUp:
		i := len(t.rowCache) - 1
		if first := t.FirstSelectedRowIndex(); first >= 0 {
			i = max(first-1, 0)
		}
		t.arriveAtRow(i, i, mods.ShiftDown(), leadCol)
	case KeyDown:
		i := min(t.LastSelectedRowIndex()+1, len(t.rowCache)-1)
		t.arriveAtRow(i, i, mods.ShiftDown(), leadCol)
	case KeyHome:
		if first := t.FirstSelectedRowIndex(); mods.ShiftDown() && first >= 0 {
			t.arriveAtRow(first, 0, true, leadCol)
		} else {
			t.arriveAtRow(0, 0, false, leadCol)
		}
	case KeyEnd:
		last := len(t.rowCache) - 1
		if lastSel := t.LastSelectedRowIndex(); mods.ShiftDown() && lastSel >= 0 {
			t.arriveAtRow(lastSel, last, true, leadCol)
		} else {
			t.arriveAtRow(last, last, false, leadCol)
		}
	default:
		return false
	}
	return true
}

// rowOpensOnRight reports whether the right arrow has a container to open on the row, which is what it does there
// instead of moving into the row's cells. A row that cannot have children has nothing to open, one that is already open
// has nothing left to open, and a filtered table opens nothing at all — a hierarchical filter shows every container it
// kept as open whatever its own state, and a flat one shows nothing beneath any row — so the cells are what the key
// reaches in every one of those cases.
func (t *Table[T]) rowOpensOnRight(row int) bool {
	if !t.hasHierarchy || t.IsFiltered() {
		return false
	}
	data := t.rowCache[row].row
	return data.CanHaveChildren() && !data.IsOpen()
}

// arriveAtRow carries out a key that moves the person through the rows: the rows between the indexes from and to,
// inclusive, replace the selection, or are added to it when extend is set; the row at to becomes the lead row; and the
// cell cursor stays in keepCol, the column it was in before the key, or -1 for row level. Only then does
// SelectionChangedCallback hear of the change, and only once, so that the callback never sees the selection emptied on
// the way or the cursor dropped to row level, where SelectByIndex and SelectRange would leave it; whatever the callback
// then does to the selection or the cursor stands. The cell the key arrived at is then scrolled into view, which is the
// row itself at row level, wherever the callback has left the row and whatever columns it has left the table.
func (t *Table[T]) arriveAtRow(from, to int, extend bool, keepCol int) {
	if extend {
		// Rows the table no longer shows leave the selection as part of the one change reported below.
		t.pruneSelection()
	} else {
		t.selMap = make(map[tid.TID]bool)
		t.selNeedsPrune = false
		t.selAnchor = ""
		t.setLead("")
	}
	// The rows come from the row cache, so adding them leaves nothing to prune.
	for i := max(min(from, to), 0); i <= min(max(from, to), len(t.rowCache)-1); i++ {
		id := t.rowCache[i].row.ID()
		t.selMap[id] = true
		if t.selAnchor == "" {
			t.selAnchor = id
		}
	}
	t.setLeadByIndex(to)
	t.setLeadColumn(keepCol)
	t.MarkForRedraw()
	// Only an empty table has no row at to, and so nothing to scroll to.
	var id tid.TID
	if to >= 0 && to < len(t.rowCache) {
		id = t.rowCache[to].row.ID()
	}
	t.notifyOfSelectionChange()
	if id != "" {
		if row := t.rowIndexSince(id, to); row >= 0 {
			// The callback may have cut the columns back, which leaves the cursor on the last one (see leadCell).
			if col := min(keepCol, len(t.Columns)-1); col < 0 {
				t.ScrollRowIntoView(row)
			} else {
				t.ScrollRowCellIntoView(row, col)
			}
		}
	}
	t.followLead()
}

// followLead hands the keyboard focus to the view showing the row the person is on when another view of the table
// holds it, since only the view holding the focus can report it on one of its rows to an assistive technology. That is
// done only within this view's window (see anyWindow), since the focus of another window is not the person's to move,
// and only for a view that can take the focus, since asking one that cannot would take it away altogether.
func (t *Table[T]) followLead() {
	if len(t.views) < 2 || t.focusedCell != nil {
		return
	}
	wnd := t.anyWindow()
	if wnd == nil {
		return
	}
	if focus := wnd.CurrentFocus(); t.isView(focus) {
		if v := t.claimingViewIn(t.axCurrentRow(), wnd, true); v != nil && v.AsPanel() != focus {
			v.RequestFocusWithoutScroll()
		}
	}
}

// cellCursorKeyDown handles the keys that mean something only while the cell cursor is on a cell, and reports whether
// it took the key. What it does not take falls through to the rest of the key handling, so that the vertical keys go on
// moving the person through the rows the way they do at row level, keeping the column, and a horizontal key carrying a
// modifier goes on working on the hierarchy.
//
// row and col are where the cursor is, as leadCell reports it.
func (t *Table[T]) cellCursorKeyDown(keyCode KeyCode, mods mod.Modifiers, row, col int) bool {
	switch {
	case IsControlAction(keyCode, mods):
		// A screen reader's users press space on the thing they are standing on to work it, and at cell level that is
		// the cell: a check box or a button within it is pressed exactly as the accessibility action on the cell
		// presses it. A cell with nothing to press falls back to what space does at row level.
		if t.axActOnCellContent(row, col, accessibility.ActionRequest{Action: accessibility.Press}, false) {
			return true
		}
	case mods&mod.NonSticky != 0:
		// A modified key is not the cursor's to act on.
		return false
	case keyCode == KeyReturn || keyCode == KeyNumPadEnter:
		// Return on a cell holding a widget the keyboard can work in opens that widget for editing, which is the other
		// half of the treegrid pattern: Escape or Return from the editor hands the focus back to the table, standing on
		// the same cell. A cell with nothing to edit does what Return does at row level, which is nothing the table
		// handles: the key is reported as untaken and goes on to the window, where the default button answers it.
		return t.FocusCell(row, col)
	case keyCode == KeyRight:
		if col+1 < len(t.Columns) {
			// The last column is the end of the row: there is no wrapping around to the next one and no stepping out
			// of the table, either of which would take the person somewhere they did not ask to go.
			t.setLeadColumn(col + 1)
			t.ScrollRowCellIntoView(row, col+1)
		}
		return true
	case keyCode == KeyLeft:
		if col > 0 {
			t.setLeadColumn(col - 1)
			t.ScrollRowCellIntoView(row, col-1)
		} else {
			// Stepping back off the first column puts the person on the row as a whole, which is where the left arrow
			// closes containers again.
			t.setLeadColumn(-1)
			t.ScrollRowIntoView(row)
		}
		return true
	case keyCode == KeyHome:
		t.setLeadColumn(0)
		t.ScrollRowCellIntoView(row, 0)
		return true
	case keyCode == KeyEnd:
		t.setLeadColumn(len(t.Columns) - 1)
		t.ScrollRowCellIntoView(row, len(t.Columns)-1)
		return true
	case keyCode == KeyEscape:
		t.setLeadColumn(-1)
		t.ScrollRowIntoView(row)
		return true
	default:
		return false
	}
	// Space on a cell with nothing to press does what space does at row level: it runs DoubleClickCallback, which is
	// the table's own activation shortcut. Return is not here, since at row level the table does not handle it at all.
	if t.DoubleClickCallback != nil && len(t.selMap) != 0 {
		SafeCall(t.DoubleClickCallback)
	}
	return true
}

// tableNavigationModifiersRecognized returns false if the key is one of the table's navigation keys and the modifiers
// include one the table attaches no meaning to for that key: only shift (extending the selection) means anything with
// the vertical keys, and only option (recursing into containers) with the horizontal ones. Any other key is not the
// table's concern here, so it is reported as recognized and left to the rest of the key handling.
func tableNavigationModifiersRecognized(keyCode KeyCode, mods mod.Modifiers) bool {
	var recognized mod.Modifiers
	switch keyCode {
	case KeyUp, KeyDown, KeyHome, KeyEnd:
		recognized = mod.Shift
	case KeyLeft, KeyRight:
		recognized = mod.Option
	default:
		return true
	}
	return mods&mod.NonSticky&^recognized == 0
}

func setOpenRecursively[T TableRowConstraint[T]](row T, open bool) bool {
	altered := false
	if row.IsOpen() != open {
		row.SetOpen(open)
		altered = true
	}
	if row.CanHaveChildren() {
		for _, child := range row.Children() {
			if setOpenRecursively(child, open) {
				altered = true
			}
		}
	}
	return altered
}

// focusCellAt attempts to give the keyboard focus to the cell at the given row and column, scrolling it into view if it
// succeeds. 'forward' says which end of the cell to enter when the cell itself isn't focusable but has focusable
// content within it, so that tabbing through a cell's widgets continues in the direction the user is moving. The cell
// has to be installed in the table before the focus can be handed to it, since Window.SetFocus() only accepts a panel
// that is already part of that window; the matching uninstallCell() is what adopts it as the focused cell if the focus
// did land inside it. Note that acquiring the cell asks the row for it via ColumnCell(), which is expected here.
func (t *Table[T]) focusCellAt(row, col int, forward bool) bool {
	if row < 0 || row >= len(t.rowCache) || col < 0 || col >= len(t.Columns) {
		return false
	}
	// The cell is focused in the view showing its row in this view's window (see anyWindow), and in none while no view
	// there shows it, since an editor nobody can see must not take the keys and the focus of another window is not the
	// person's to move.
	wnd := t.anyWindow()
	if wnd == nil {
		return false
	}
	if v := t.claimingViewIn(row, wnd, false); v != t {
		return v != nil && v.focusCellAt(row, col, forward)
	}
	cell := t.cell(row, col)
	if cell.Hidden {
		return false
	}
	// What can take the focus is asked with the cell attached, since a link takes none inside a cell; see Panel.inCell.
	// Only the parent is set, leaving the layout installCell does to the cell the focus is handed to.
	parent := cell.parent
	cell.parent = t.AsPanel()
	target := cell
	if !target.Focusable() {
		if forward {
			target = cell.FirstFocusableChild()
		} else {
			target = cell.LastFocusableChild()
		}
	}
	cell.parent = parent
	if target == nil {
		// Nothing in this cell can take the focus. Don't hand a non-focusable panel to SetFocus(), since it would
		// remove the focus entirely rather than leaving it where it was.
		return false
	}
	t.installCell(cell, t.CellFrame(row, col))
	wnd.SetFocus(target)
	t.uninstallCell(cell, row, col)
	t.ScrollRowCellIntoView(row, col)
	return t.focusedCell == cell
}

// focusAdjacentCell moves the keyboard focus from the currently focused cell to the next ('forward' is true) or the
// previous focusable cell, in row-major order. It deliberately doesn't wrap around: returning false at either end is
// what lets a Tab out of the last cell continue on to whatever follows the table.
func (t *Table[T]) focusAdjacentCell(forward bool) bool {
	if t.focusedCell == nil {
		return false
	}
	wnd := t.Window()
	if wnd == nil {
		return false
	}
	// A cell can hold more than one focusable widget, so exhaust the current cell's own focus chain before looking at
	// any other cell.
	if i, focusables := collectFocusables(t.focusedCell, wnd.CurrentFocus(), nil); i != -1 {
		if forward {
			if i+1 < len(focusables) {
				wnd.SetFocus(focusables[i+1])
				return true
			}
		} else if i > 0 {
			wnd.SetFocus(focusables[i-1])
			return true
		}
	}
	row := t.focusedCellRowIndex
	col := t.focusedCellColumn
	if forward {
		for c := col + 1; c < len(t.Columns); c++ {
			if t.focusCellAt(row, c, true) {
				return true
			}
		}
		for r := row + 1; r < len(t.rowCache); r++ {
			for c := range len(t.Columns) {
				if t.focusCellAt(r, c, true) {
					return true
				}
			}
		}
		return false
	}
	for c := col - 1; c >= 0; c-- {
		if t.focusCellAt(row, c, false) {
			return true
		}
	}
	for r := row - 1; r >= 0; r-- {
		for c := range slices.Backward(t.Columns) {
			if t.focusCellAt(r, c, false) {
				return true
			}
		}
	}
	return false
}

// PruneSelectionOfUndisclosedNodes removes any nodes in the selection map that are no longer disclosed from the
// selection map.
func (t *Table[T]) PruneSelectionOfUndisclosedNodes() {
	if t.pruneSelection() {
		t.notifyOfSelectionChange()
	}
}

// pruneSelection is PruneSelectionOfUndisclosedNodes without the notification, for a caller that reports the change
// itself. Returns true if the selection changed.
func (t *Table[T]) pruneSelection() bool {
	if !t.selNeedsPrune {
		return false
	}
	t.selNeedsPrune = false
	if len(t.selMap) == 0 {
		return false
	}
	oldLen := len(t.selMap)
	selMap := make(map[tid.TID]bool, oldLen)
	for _, entry := range t.rowCache {
		id := entry.row.ID()
		if t.selMap[id] {
			selMap[id] = true
		}
	}
	t.selMap = selMap
	t.pruneLead()
	return len(selMap) != oldLen
}

// FirstSelectedRowIndex returns the first selected row index, or -1 if there is no selection.
func (t *Table[T]) FirstSelectedRowIndex() int {
	if len(t.selMap) == 0 {
		return -1
	}
	for i, entry := range t.rowCache {
		if t.selMap[entry.row.ID()] {
			return i
		}
	}
	return -1
}

// LastSelectedRowIndex returns the last selected row index, or -1 if there is no selection.
func (t *Table[T]) LastSelectedRowIndex() int {
	if len(t.selMap) == 0 {
		return -1
	}
	for i := len(t.rowCache) - 1; i >= 0; i-- {
		if t.selMap[t.rowCache[i].row.ID()] {
			return i
		}
	}
	return -1
}

// LeadRowIndex returns the index of the lead row — the row the person is on, which is the last one a gesture or a call
// moved the selection to. Will be -1 if there is no lead row or the table is no longer showing it. It is what the
// keyboard focus is reported on, so that a screen reader lands on the row the person moved to rather than on the table
// as a whole, while it is still one of the selected rows; see Table.axCurrentRow.
func (t *Table[T]) LeadRowIndex() int {
	if t.lead == "" {
		return -1
	}
	return t.axRowIndexForID(t.lead)
}

// LeadColumnIndex returns the index of the column the cell cursor is on, or -1 when the person is at row level, which
// is where a table starts and where every mouse gesture but a click into a widget one of the cells holds leaves it. The
// cursor sits on one cell of the lead row: the table draws a ring around that cell and reports the keyboard focus on
// it, so that a screen reader reads the cells of a row out as the person moves across them with the left and right
// arrows. See the Table type comment for the keys and SetLeadCell to move the cursor from code.
func (t *Table[T]) LeadColumnIndex() int {
	_, col := t.leadCell()
	return col
}

// SetLeadCell puts the cell cursor on the given cell, making that row the whole of the selection and the row the person
// is on, and scrolls the cell into view. A column of -1 puts the person at row level, on the row alone, and scrolls the
// row into view rather than any one cell of it. SelectionChangedCallback, when the selection changes, runs once the
// person is on the cell. Reports false, changing nothing, if the row names no row the table is showing or the column
// names no column it has.
func (t *Table[T]) SetLeadCell(row, col int) bool {
	if row < 0 || row >= len(t.rowCache) || col < -1 || col >= len(t.Columns) {
		return false
	}
	// Replacing the selection with the row, rather than adding to it, is what the arrow keys do. It is done the way the
	// accessibility actions do it rather than with ClearSelection and SelectByIndex, so that SelectionChangedCallback
	// hears of one change rather than two, and hears nothing at all when the row was the whole of the selection
	// already: an assistive technology stepping the cursor across the cells of a row asks for this once per cell, and
	// the selection is the same row every time.
	id := t.rowCache[row].row.ID()
	t.axSelectOnly(id, col)
	// The row is looked up again, since the SelectionChangedCallback axSelectOnly runs may have changed the rows.
	if row = t.rowIndexSince(id, row); row >= 0 {
		// The callback may also have cut the columns back, which leaves the cursor on the last one (see leadCell).
		if col = min(col, len(t.Columns)-1); col < 0 {
			// At row level there is no one cell to bring into view: the row is what the person is on, so the row is
			// what is scrolled to, exactly as the keys that step back out of the cells do.
			t.ScrollRowIntoView(row)
		} else {
			t.ScrollRowCellIntoView(row, col)
		}
	}
	t.followLead()
	return true
}

// rowIndexSince returns the index of the row with the given id, which was at index was before something that may have
// changed the rows ran, or -1 if the table no longer shows it. Only a row that has moved costs a walk of the rows.
func (t *Table[T]) rowIndexSince(id tid.TID, was int) int {
	if was >= 0 && was < len(t.rowCache) && t.rowCache[was].row.ID() == id {
		return was
	}
	return t.axRowIndexForID(id)
}

// setLeadColumn moves the cell cursor to the given column, or to row level for -1. As with the lead row, a change to it
// has to reach an assistive technology and a window is described again only once it has been drawn, so the redraw is
// what republishes it — and the ring the cursor is drawn as has to be repainted in its new place regardless.
func (t *Table[T]) setLeadColumn(col int) {
	if t.leadColumn == col {
		return
	}
	t.leadColumn = col
	t.MarkForRedraw()
}

// leadCell returns the row and column the cell cursor is on, or -1, -1 when the person is at row level. A cursor needs
// a row to sit on and a column to sit in, so it answers with nothing at all when the row the person is on is no longer
// selected or no longer shown or the table has lost all of its columns, and with the last column the table still has
// when the columns it named have been cut back. It reads state and changes none: the drawing and the description of a
// table both ask it where the cursor is, and neither is a place to be moving the cursor from or scheduling redraws in.
// The stored column is brought back in line by pruneLead, which runs wherever the rows or the selection change, and a
// stored value left stale in the meantime is harmless, since this is what everything asks. The row the cursor stands on
// is the lead row alone, rather than whatever axCurrentRow falls back to: a cursor that hopped to another row as soon
// as the lead row left the selection would be standing where LeadRowIndex says nobody is.
//
// Nothing but the cursor's own column is looked at while the person is at row level, so a table nobody has entered the
// cells of pays nothing for any of this.
func (t *Table[T]) leadCell() (row, col int) {
	if t.leadColumn < 0 || len(t.Columns) == 0 || t.lead == "" || !t.selMap[t.lead] {
		return -1, -1
	}
	if row = t.axRowIndexForID(t.lead); row < 0 {
		return -1, -1
	}
	return row, min(t.leadColumn, len(t.Columns)-1)
}

// setLead moves the row the person is on. A change to it that leaves the selection alone — an arrow key onto a row that
// was selected already — still has to reach an assistive technology, and a window is described again only once it has
// been drawn, so the redraw is what republishes it.
func (t *Table[T]) setLead(id tid.TID) {
	if t.lead == id {
		return
	}
	t.lead = id
	t.MarkForRedraw()
}

// setLeadByIndex moves the row the person is on to the row at the given index, and does nothing when the index names no
// row the table is showing.
func (t *Table[T]) setLeadByIndex(index int) {
	if index >= 0 && index < len(t.rowCache) {
		t.setLead(t.rowCache[index].row.ID())
	}
}

// pruneLead lets go of a lead row the table is no longer showing or no longer holds in the selection. Keeping a stale
// one would do no harm — axCurrentRow tests both before the focus is reported on it — but the row cache has just been
// rebuilt or walked here, so this is where it costs nothing.
func (t *Table[T]) pruneLead() {
	if t.lead != "" && (!t.selMap[t.lead] || t.axRowIndexForID(t.lead) < 0) {
		t.setLead("")
		// The cell cursor lives on the lead row, so it goes with it.
		t.setLeadColumn(-1)
		return
	}
	// This is also where the cursor's column is brought back in line with the columns the table has, since leadCell
	// only reads it: a cursor past the last column is pulled back to it, and a table that has lost all of its columns
	// has nowhere to put a cursor at all, which is what a column of -1 says.
	if t.leadColumn >= len(t.Columns) {
		t.setLeadColumn(len(t.Columns) - 1)
	}
}

// axCurrentRow returns the index of the row the person is on, which is the row the keyboard focus is reported on: the
// lead row, while the table is still showing it and it is still selected, and otherwise the first selected row. The
// result is -1 when nothing is selected, since the selection is what a table is "on" — an assistive technology reads
// the rows it holds — and there is then nowhere within the table to report the focus.
func (t *Table[T]) axCurrentRow() int {
	if t.lead != "" && t.selMap[t.lead] {
		if row := t.axRowIndexForID(t.lead); row >= 0 {
			return row
		}
	}
	return t.FirstSelectedRowIndex()
}

// IsRowOrAnyParentSelected returns true if the specified row index or any of its parents are selected.
func (t *Table[T]) IsRowOrAnyParentSelected(index int) bool {
	if index < 0 || index >= len(t.rowCache) {
		return false
	}
	for index >= 0 {
		if t.selMap[t.rowCache[index].row.ID()] {
			return true
		}
		index = t.rowCache[index].parent
	}
	return false
}

// IsRowSelected returns true if the specified row index is selected.
func (t *Table[T]) IsRowSelected(index int) bool {
	if index < 0 || index >= len(t.rowCache) {
		return false
	}
	return t.selMap[t.rowCache[index].row.ID()]
}

// SelectedRows returns the currently selected rows. If 'minimal' is true, then children of selected rows that may also
// be selected are not returned, just the topmost row that is selected in any given hierarchy.
func (t *Table[T]) SelectedRows(minimal bool) []T {
	t.PruneSelectionOfUndisclosedNodes()
	if len(t.selMap) == 0 {
		return nil
	}
	rows := make([]T, 0, len(t.selMap))
	for _, entry := range t.rowCache {
		if t.selMap[entry.row.ID()] && (!minimal || entry.parent == -1 || !t.IsRowOrAnyParentSelected(entry.parent)) {
			rows = append(rows, entry.row)
		}
	}
	return rows
}

// CopySelectionMap returns a copy of the current selection map.
func (t *Table[T]) CopySelectionMap() map[tid.TID]bool {
	t.PruneSelectionOfUndisclosedNodes()
	return copySelMap(t.selMap)
}

// SetSelectionMap sets the current selection map.
func (t *Table[T]) SetSelectionMap(selMap map[tid.TID]bool) {
	t.selMap = copySelMap(selMap)
	t.selNeedsPrune = true
	// A selection replaced from code puts the person on a row rather than on one of its cells.
	t.setLeadColumn(-1)
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

func copySelMap(selMap map[tid.TID]bool) map[tid.TID]bool {
	result := make(map[tid.TID]bool, len(selMap))
	maps.Copy(result, selMap)
	return result
}

// HasSelection returns true if there is a selection.
func (t *Table[T]) HasSelection() bool {
	t.PruneSelectionOfUndisclosedNodes()
	return len(t.selMap) != 0
}

// SelectionCount returns the number of rows explicitly selected.
func (t *Table[T]) SelectionCount() int {
	t.PruneSelectionOfUndisclosedNodes()
	return len(t.selMap)
}

// ClearSelection clears the selection.
func (t *Table[T]) ClearSelection() {
	if len(t.selMap) == 0 {
		return
	}
	t.selMap = make(map[tid.TID]bool)
	t.selNeedsPrune = false
	t.selAnchor = ""
	t.setLead("")
	t.setLeadColumn(-1)
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// SelectAll selects all rows.
func (t *Table[T]) SelectAll() {
	t.selMap = make(map[tid.TID]bool, len(t.rowCache))
	t.selNeedsPrune = false
	t.selAnchor = ""
	for _, cache := range t.rowCache {
		id := cache.row.ID()
		t.selMap[id] = true
		if t.selAnchor == "" {
			t.selAnchor = id
		}
	}
	// The row the person is on is left where it was, since selecting everything does not move anyone: what it changes
	// is what else is selected around them. A lead that named no row the table is showing lands on the first row, which
	// is where a table with everything selected and nowhere in particular to be reads from.
	if !t.selMap[t.lead] {
		var first tid.TID
		if len(t.rowCache) != 0 {
			first = t.rowCache[0].row.ID()
		}
		t.setLead(first)
	}
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// SelectByIndex selects the given indexes. The first one will be considered the anchor selection if no existing anchor
// selection exists.
func (t *Table[T]) SelectByIndex(indexes ...int) {
	for _, index := range indexes {
		if index < 0 || index >= len(t.rowCache) {
			continue
		}
		id := t.rowCache[index].row.ID()
		t.selMap[id] = true
		t.selNeedsPrune = true
		if t.selAnchor == "" {
			t.selAnchor = id
		}
		// The last row actually selected is the one the person has arrived on, which is what the row the keyboard
		// focus is reported on is worked out from. Selecting from code puts the person on the row itself rather than
		// on one of its cells, so the cell cursor goes back to row level.
		t.setLead(id)
		t.setLeadColumn(-1)
	}
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// SelectRange selects the given range. The start will be considered the anchor selection if no existing anchor
// selection exists.
func (t *Table[T]) SelectRange(start, end int) {
	start = max(start, 0)
	end = min(end, len(t.rowCache)-1)
	if start > end {
		return
	}
	for i := start; i <= end; i++ {
		id := t.rowCache[i].row.ID()
		t.selMap[id] = true
		t.selNeedsPrune = true
		if t.selAnchor == "" {
			t.selAnchor = id
		}
	}
	// The end of the range is where a selection made by dragging or by shift-arrowing has arrived, so that is the row
	// the person is on. As with SelectByIndex, the cell cursor goes back to row level.
	t.setLeadByIndex(end)
	t.setLeadColumn(-1)
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// DeselectByIndex deselects the given indexes.
func (t *Table[T]) DeselectByIndex(indexes ...int) {
	for _, index := range indexes {
		if index >= 0 && index < len(t.rowCache) {
			delete(t.selMap, t.rowCache[index].row.ID())
		}
	}
	// The row the person is on may be one of the rows just taken out of the selection, and a lead row that is no longer
	// selected is no row at all: it goes, and the cell cursor standing on it goes with it.
	t.pruneLead()
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// DeselectRange deselects the given range.
func (t *Table[T]) DeselectRange(start, end int) {
	start = max(start, 0)
	end = min(end, len(t.rowCache)-1)
	if start > end {
		return
	}
	for i := start; i <= end; i++ {
		delete(t.selMap, t.rowCache[i].row.ID())
	}
	// As with DeselectByIndex, a lead row that is no longer selected goes, taking the cell cursor with it.
	t.pruneLead()
	t.MarkForRedraw()
	t.notifyOfSelectionChange()
}

// DiscloseRow ensures the given row can be viewed by opening all parents that lead to it. Returns true if any
// modification was made. A hierarchical filter already shows every container it kept as open, so nothing is done while
// one is applied.
func (t *Table[T]) DiscloseRow(row T, delaySync bool) bool {
	if t.hierarchicalFilter {
		return false
	}
	modified := false
	p := row.Parent()
	var zero T
	for p != zero {
		if !p.IsOpen() {
			p.SetOpen(true)
			modified = true
		}
		p = p.Parent()
	}
	if modified {
		if delaySync {
			t.EventuallySyncToModel()
		} else {
			t.SyncToModel()
		}
	}
	return modified
}

// RootRowCount returns the number of top-level rows. While a filter is applied, this is the number of rows the filter
// shows at the top level: every row that passed, for ApplyFilter, or the root rows kept, for ApplyHierarchicalFilter.
func (t *Table[T]) RootRowCount() int {
	switch {
	case t.hierarchicalFilter:
		return len(t.filterRoots)
	case t.filteredRows != nil:
		return len(t.filteredRows)
	default:
		return t.Model.RootRowCount()
	}
}

// RootRows returns the top-level rows. Do not alter the returned list. While a filter is applied, these are the rows
// the filter shows at the top level: every row that passed, for ApplyFilter, or the root rows kept, for
// ApplyHierarchicalFilter.
func (t *Table[T]) RootRows() []T {
	switch {
	case t.hierarchicalFilter:
		return t.filterRoots
	case t.filteredRows != nil:
		return t.filteredRows
	default:
		return t.Model.RootRows()
	}
}

// SetRootRows sets the top-level rows this table will display. This will call SyncToModel() automatically.
func (t *Table[T]) SetRootRows(rows []T) {
	t.clearFilter()
	t.Model.SetRootRows(rows)
	t.selMap = make(map[tid.TID]bool)
	t.selNeedsPrune = false
	t.selAnchor = ""
	t.SyncToModel()
}

// SyncToModel causes the table to update its internal caches to reflect the current model, measuring every row it
// shows.
func (t *Table[T]) SyncToModel() {
	t.rowHeights = nil
	t.rowHeightsTheme = themeGeneration.Load()
	t.syncToModel()
}

// syncToModel is SyncToModel, except that a row with a height kept for it isn't measured again (see keepRowHeights).
func (t *Table[T]) syncToModel() {
	roots := t.RootRows()
	// A filter applied by ApplyFilter presents the rows that passed as a flat list: disclosedChildren shows nothing
	// beneath any of them, whatever they are, so the table has no hierarchy while one is applied, however many
	// containers passed the filter. Saying otherwise would draw a disclosure triangle, with a hit rect, that opens onto
	// nothing and would describe such a row to an assistive technology as expandable, expanded and openable when there
	// is nothing there to open.
	t.hasHierarchy = false
	if !t.flatFilter() {
		for _, row := range roots {
			if row.CanHaveChildren() {
				t.hasHierarchy = true
				break
			}
		}
	}
	// Every row is in place before any is measured, since measuring runs the application's code, which may look at the
	// rows or change the model.
	cache := make([]tableCache[T], 0, len(roots))
	for _, row := range roots {
		cache = t.appendRowCacheEntries(cache, row, -1, 0)
	}
	t.rowCache = cache
	if !t.measureRows(cache) && t.rowCacheReplaced(cache) {
		return // A sync made while measuring a row has done the rest, for the model as it is now.
	}
	t.selNeedsPrune = true
	// The row cache was just thrown away and rebuilt, so the row the person was on may no longer be among the rows the
	// table shows — a row that was filtered out, or whose container was closed.
	t.pruneLead()
	t.fitViewFrames()
	t.MarkForRedraw()
	// The row cache was just thrown away and rebuilt, so a cell that holds the keyboard focus needs to have its row
	// located again, or be released if its row is no longer being displayed at all.
	t.validateFocusedCell()
}

// disclosedChildren returns the children the table shows beneath the row. A filter applied by ApplyFilter shows none,
// since it presents the rows that passed as a flat list. One applied by ApplyHierarchicalFilter shows the children it
// kept, whether or not the row is open. Otherwise, the row's children are shown when it is open.
func (t *Table[T]) disclosedChildren(row T) []T {
	if !row.CanHaveChildren() {
		return nil
	}
	switch {
	case t.hierarchicalFilter:
		return t.filterChildren[row.ID()]
	case t.filteredRows != nil:
		return nil
	case row.IsOpen():
		return row.Children()
	default:
		return nil
	}
}

// isRowDisclosed returns true if the table shows the row's children, which a hierarchical filter always does for the
// containers it keeps.
func (t *Table[T]) isRowDisclosed(row T) bool {
	return t.hierarchicalFilter || row.IsOpen()
}

// appendRowCacheEntries appends unmeasured entries for the row and the rows disclosed beneath it to the cache.
func (t *Table[T]) appendRowCacheEntries(cache []tableCache[T], row T, parentIndex, depth int) []tableCache[T] {
	index := len(cache)
	cache = append(cache, tableCache[T]{row: row, parent: parentIndex, depth: depth})
	for _, child := range t.disclosedChildren(row) {
		cache = t.appendRowCacheEntries(cache, child, index, depth+1)
	}
	return cache
}

// measureRows measures the rows of the cache, which the table holds, through rowHeight. It returns false, leaving the
// rest to it, if measuring a row ran another pass, which measured the rows of this cache again or replaced it.
func (t *Table[T]) measureRows(cache []tableCache[T]) bool {
	for i := range cache {
		t.measuredRows = i
		height := t.rowHeight(cache[i].row, i, cache[i].depth)
		// Another pass ends with every row of its cache counted, which is past i when that is this cache.
		if t.measuredRows != i || t.rowCacheReplaced(cache) {
			return false
		}
		cache[i].height = height
	}
	t.measuredRows = len(cache)
	return true
}

// rowCacheReplaced returns true if the table no longer holds the given row cache, as happens when measuring a row runs
// the application's code and that syncs the table.
func (t *Table[T]) rowCacheReplaced(cache []tableCache[T]) bool {
	return len(t.rowCache) != len(cache) || (len(cache) != 0 && &t.rowCache[0] != &cache[0])
}

// rowHeight returns the height of the row, measuring it unless the height kept for it was measured with the row
// indented as it is now.
func (t *Table[T]) rowHeight(rowData T, row, depth int) float32 {
	// Measuring runs the application's code, which may sync the table and so drop or replace the map.
	heights := t.rowHeights
	if heights == nil {
		return t.heightForColumns(rowData, row, depth)
	}
	id := rowData.ID()
	indent := t.CurrentHierarchyIndent() * float32(depth+1)
	if kept, ok := heights[id]; ok && kept.indent == indent {
		return kept.height
	}
	height := t.heightForColumns(rowData, row, depth)
	heights[id] = keptRowHeight{height: height, indent: indent}
	return height
}

// keepRowHeights has the table keep the height of each row it measures from here on, by ID, starting with those of the
// rows it shows, until SyncToModel or SyncRowHeights measures them all again. A change of filter calls it before it
// changes anything, since a height is kept for the indent it was measured at, and then measures only the rows it shows
// that have none. Heights measured before the theme last changed are not kept, since the fonts may have changed with
// it.
func (t *Table[T]) keepRowHeights() {
	if generation := themeGeneration.Load(); t.rowHeightsTheme != generation {
		t.rowHeightsTheme = generation
		t.DiscardRowHeights()
		return
	}
	if t.rowHeights != nil {
		return
	}
	t.rowHeights = make(map[tid.TID]keptRowHeight, t.measuredRows)
	indent := t.CurrentHierarchyIndent()
	// A change of filter made while a pass measures a row keeps only the heights that pass has measured.
	for i := range t.rowCache[:t.measuredRows] {
		t.rowHeights[t.rowCache[i].row.ID()] = keptRowHeight{
			height: t.rowCache[i].height,
			indent: indent * float32(t.rowCache[i].depth+1),
		}
	}
}

// DiscardRowHeights drops the row heights kept for the next change of filter (see ApplyFilter), which then measures
// every row it shows. Call it when what the rows show has changed and the table is about to be synced by applying a
// filter to them again rather than by SyncToModel().
func (t *Table[T]) DiscardRowHeights() {
	// Not nil, so that keepRowHeights takes none from the row cache.
	t.rowHeights = make(map[tid.TID]keptRowHeight)
}

func (t *Table[T]) heightForColumns(rowData T, row, depth int) float32 {
	var height float32
	// Measuring a cell runs the application's code, which may change how many columns there are.
	for col := 0; col < len(t.Columns); col++ {
		w := t.Columns[col].Current
		if w <= 0 {
			continue
		}
		w -= t.Padding.Left + t.Padding.Right
		if t.Columns[col].ID == t.HierarchyColumnID {
			if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
				w -= t.Padding.Left + hierarchyIndent*float32(depth+1)
			}
		}
		size := t.cellPrefSize(rowData, row, col, w)
		size.Height += t.Padding.Top + t.Padding.Bottom
		if height < size.Height {
			height = size.Height
		}
	}
	return max(xmath.Ceil(height), t.MinimumRowHeight)
}

// cellPrefSize returns the preferred size of the row's cell in the column at the given width, or at any width when it is
// 0 or less. A row that keeps the sizes of its cells (see TableRowCellSizes) is asked for the cell only when it keeps
// no size for it.
func (t *Table[T]) cellPrefSize(rowData T, row, col int, widthConstraint float32) geom.Size {
	sizes, keeps := any(rowData).(TableRowCellSizes)
	if keeps {
		if size, kept := sizes.KeptCellSize(row, col, widthConstraint); kept {
			return size
		}
	}
	_, size, _ := t.cellFor(rowData, row, col).Sizes(geom.NewSize(widthConstraint, 0))
	if keeps {
		sizes.KeepCellSize(row, col, widthConstraint, size)
	}
	return size
}

// SizeColumnsToFitWithExcessIn sizes each column to its preferred size, with the exception of the column with the given
// ID, which gets set to any remaining width left over, but no less than its Minimum. If the provided column ID doesn't
// exist, the first column will be used instead.
//
// When this view is itself the content of a ScrollPanel, the width filled is the one the ScrollPanel's current size
// lets it show, less that of the vertical scroll bar when the rows need one. Otherwise, it is this view's own width.
// The views of a table share its columns, so they are expected to share a width, too.
//
// The columns are not fitted again on their own. Call this again when the width to fill changes or the rows do, since
// they may then need the vertical scroll bar, or no longer need it. In a ScrollPanel, do so from the ScrollPanel's
// FrameChangeCallback rather than the table's, as the table's frame does not shrink until its columns do. When calling
// it at any other time, mark the ScrollPanel for layout afterward.
func (t *Table[T]) SizeColumnsToFitWithExcessIn(columnID int) {
	for {
		excessColumnIndex := max(t.ColumnIndexForID(columnID), 0)
		current, ok := t.fittedColumnWidths(func(int) bool { return true },
			func(col int) bool { return col != excessColumnIndex })
		if !ok {
			continue
		}
		var used float32
		if t.ShowColumnDivider {
			used = float32(len(t.Columns)) + t.leadingColumnDividerWidth()
			if !t.ShowLastColumnDivider && len(t.Columns) != 0 {
				used--
			}
		}
		for col := range current {
			if col == excessColumnIndex {
				continue
			}
			t.Columns[col].Current = current[col]
			used += current[col]
		}
		fill := func(besideBar bool) bool {
			if excessColumnIndex < len(t.Columns) {
				col := &t.Columns[excessColumnIndex]
				col.Current = max(t.widthToFill(besideBar)-used, col.Minimum)
			}
			return t.syncFittedRowHeights()
		}
		// Rows that need the bar even at their minimum height are spared being measured at the full width first.
		start, endBefore := t.CurrentDrawRowRange()
		besideBar := t.needsVerticalBar(float32(endBefore-start) * t.MinimumRowHeight * t.Scale().Y)
		if !fill(besideBar) {
			continue
		}
		if !besideBar {
			// How tall the rows are may turn on the width just given to the excess column.
			if _, pref, _ := t.Sizes(geom.Size{}); t.needsVerticalBar(pref.Height) && !fill(true) {
				continue
			}
		}
		return
	}
}

// contentScroller returns the ScrollPanel this view is itself the content of, or nil if there is none.
func (t *Table[T]) contentScroller() *ScrollPanel {
	if s := t.ScrollRoot(); s != nil && t.parent == s.contentView {
		return s
	}
	return nil
}

// widthToFill returns the width inside this view's border for SizeColumnsToFitWithExcessIn to fill. besideBar leaves
// room for the vertical bar of the ScrollPanel this view is the content of.
func (t *Table[T]) widthToFill(besideBar bool) float32 {
	s := t.contentScroller()
	if s == nil {
		return t.ContentRect(false).Width
	}
	width := s.viewSize().Width
	if besideBar {
		width -= s.verticalBar.MinimumThickness
	}
	// DefaultSizes rounds up, so filling a fraction would make the table wider than the view.
	width = xmath.Floor(width / t.Scale().X)
	if border := t.Border(); border != nil {
		width -= border.Insets().Width()
	}
	return width
}

// needsVerticalBar returns true if this view is the content of a ScrollPanel that shows its vertical bar when this
// view's preferred height, in the ScrollPanel's coordinates, is the given one.
func (t *Table[T]) needsVerticalBar(height float32) bool {
	s := t.contentScroller()
	return s != nil && s.heightBehavior != behavior.Follow && s.viewSize().Height < height
}

// SizeColumnsToFit sizes each column to its preferred size. If 'adjust' is true, the FrameRect of each view will be set
// to its preferred size as well, and the view marked for layout.
func (t *Table[T]) SizeColumnsToFit(adjust bool) {
	all := func(int) bool { return true }
	for {
		if current, ok := t.fittedColumnWidths(all, all); ok {
			for col := range current {
				t.Columns[col].Current = current[col]
			}
			if t.syncFittedRowHeights() {
				break
			}
		}
	}
	if adjust {
		t.fitViewFrames()
	}
}

// SizeColumnToFit sizes the specified column to its preferred size. If 'adjust' is true, the FrameRect of each view
// will be set to its preferred size as well, and the view marked for layout.
func (t *Table[T]) SizeColumnToFit(col int, adjust bool) {
	only := func(c int) bool { return c == col }
	for {
		if col < 0 || col >= len(t.Columns) {
			return
		}
		if current, ok := t.fittedColumnWidths(only, only); ok {
			t.Columns[col].Current = current[col]
			if t.syncFittedRowHeights() {
				break
			}
		}
	}
	if adjust {
		t.fitViewFrames()
	}
}

// fittedColumnWidths sets the width of each column that zero reports true for to 0, so that a cell built to its width
// (see CellWidth) is measured at its natural width, then returns the width that fits the cells of the rows the table
// shows for each column that fit reports true for, and the minimum width for the others. Measuring a cell runs the
// application's code, so it returns false, for the caller to start over, if that syncs the table or changes its
// columns, as sizing them does.
func (t *Table[T]) fittedColumnWidths(zero, fit func(col int) bool) (widths []float32, ok bool) {
	for col := range t.Columns {
		if zero(col) {
			t.Columns[col].Current = 0
		}
	}
	columns := slices.Clone(t.Columns)
	widths = make([]float32, len(t.Columns))
	for col := range widths {
		widths[col] = max(t.Columns[col].Minimum, 0)
	}
	cache := t.rowCache
	for row := range cache {
		for col := range t.Columns {
			if !fit(col) {
				continue
			}
			pref := t.cellPrefSize(cache[row].row, row, col, 0)
			if t.rowCacheReplaced(cache) || t.columnsChanged(columns) {
				return nil, false
			}
			minimum := t.Columns[col].AutoMinimum
			if minimum > 0 && pref.Width < minimum {
				pref.Width = minimum
			} else {
				maximum := t.Columns[col].AutoMaximum
				if maximum > 0 && pref.Width > maximum {
					pref.Width = maximum
				}
			}
			pref.Width += t.Padding.Left + t.Padding.Right
			if t.Columns[col].ID == t.HierarchyColumnID {
				if hierarchyIndent := t.CurrentHierarchyIndent(); hierarchyIndent > 0 {
					pref.Width += t.Padding.Left + hierarchyIndent*float32(cache[row].depth+1)
				}
			}
			if widths[col] < pref.Width {
				widths[col] = pref.Width
			}
		}
	}
	return widths, true
}

// syncFittedRowHeights measures the rows at the column widths just fitted, returning false if measuring a cell synced
// the table or changed its columns, which calls for fitting them again.
func (t *Table[T]) syncFittedRowHeights() bool {
	cache := t.rowCache
	columns := slices.Clone(t.Columns)
	t.SyncRowHeights()
	return !t.rowCacheReplaced(cache) && !t.columnsChanged(columns)
}

// columnsChanged returns true if the table's columns differ from the given copy of them. Widths are compared bit for
// bit, so that a NaN matches itself.
func (t *Table[T]) columnsChanged(columns []ColumnInfo) bool {
	return !slices.EqualFunc(t.Columns, columns, func(a, b ColumnInfo) bool {
		return a.ID == b.ID && math.Float32bits(a.Current) == math.Float32bits(b.Current) &&
			math.Float32bits(a.Minimum) == math.Float32bits(b.Minimum) &&
			math.Float32bits(a.Maximum) == math.Float32bits(b.Maximum) &&
			math.Float32bits(a.AutoMinimum) == math.Float32bits(b.AutoMinimum) &&
			math.Float32bits(a.AutoMaximum) == math.Float32bits(b.AutoMaximum)
	})
}

// SyncRowHeights recalculates the height of each row based on the current column widths. Call this after adjusting
// column widths directly (i.e. outside of the SizeColumns* methods) so that rows whose content wraps to a height that
// depends on the available width are given the correct amount of vertical space.
func (t *Table[T]) SyncRowHeights() {
	t.rowHeights = nil // So that every row is measured
	t.rowHeightsTheme = themeGeneration.Load()
	if t.measureRows(t.rowCache) {
		// Rows have moved vertically, so a cell that holds the keyboard focus needs its frame brought up to date.
		t.validateFocusedCell()
	}
}

// EventuallySizeColumnsToFit sizes each column to its preferred size after a short delay, allowing multiple
// back-to-back calls to this function to only do work once. If 'adjust' is true, the FrameRect of each view will be set
// to its preferred size as well, and the view marked for layout.
func (t *Table[T]) EventuallySizeColumnsToFit(adjust bool) {
	if !t.awaitingSizeColumnsToFit {
		t.awaitingSizeColumnsToFit = true
		// The work is done through the primary view, since the view asking may have been removed by then.
		state := t.tableState
		InvokeTaskAfter(func() {
			defer func() { state.awaitingSizeColumnsToFit = false }()
			state.views[0].SizeColumnsToFit(adjust)
		}, 20*time.Millisecond)
	}
}

// EventuallySyncToModel syncs the table to its underlying model after a short delay, allowing multiple back-to-back
// calls to this function to only do work once.
func (t *Table[T]) EventuallySyncToModel() {
	if !t.awaitingSyncToModel {
		t.awaitingSyncToModel = true
		// The work is done through the primary view, since the view asking may have been removed by then.
		state := t.tableState
		InvokeTaskAfter(func() {
			defer func() { state.awaitingSyncToModel = false }()
			state.views[0].SyncToModel()
		}, 20*time.Millisecond)
	}
}

// DefaultSizes provides the default sizing.
func (t *Table[T]) DefaultSizes(_ geom.Size) (minSize, prefSize, maxSize geom.Size) {
	for col := range t.Columns {
		prefSize.Width += t.Columns[col].Current
	}
	startRow, endBeforeRow := t.CurrentDrawRowRange()
	for _, cache := range t.rowCache[startRow:endBeforeRow] {
		prefSize.Height += cache.height
	}
	if t.ShowColumnDivider {
		prefSize.Width += float32(len(t.Columns)) + t.leadingColumnDividerWidth()
		if !t.ShowLastColumnDivider && len(t.Columns) != 0 {
			prefSize.Width--
		}
	}
	if t.ShowRowDivider && endBeforeRow > startRow {
		prefSize.Height += float32((endBeforeRow - startRow) - 1)
	}
	if border := t.Border(); border != nil {
		prefSize = prefSize.Add(border.Insets().Size())
	}
	prefSize = prefSize.Ceil()
	return prefSize, prefSize, prefSize
}

// RowFromIndex returns the row data for the given index.
func (t *Table[T]) RowFromIndex(index int) T {
	if index < 0 || index >= len(t.rowCache) {
		var zero T
		return zero
	}
	return t.rowCache[index].row
}

// RowToIndex returns the row's index within the displayed data, or -1 if it isn't currently in the disclosed rows.
func (t *Table[T]) RowToIndex(rowData T) int {
	id := rowData.ID()
	for row, data := range t.rowCache {
		if data.row.ID() == id {
			return row
		}
	}
	return -1
}

// LastRowIndex returns the index of the last row. Will be -1 if there are no rows.
func (t *Table[T]) LastRowIndex() int {
	return len(t.rowCache) - 1
}

// ScrollRowIntoView scrolls the row at the given index into view, within the view showing it in this view's window or,
// when this view is in none, in the window of the first view that is in one. Nothing is scrolled while no view there
// shows the row.
func (t *Table[T]) ScrollRowIntoView(row int) {
	if v := t.claimingViewIn(row, t.anyWindow(), false); v != nil {
		if frame := v.RowFrame(row); !frame.Empty() {
			v.ScrollRectIntoView(frame)
		}
	}
}

// ScrollRowCellIntoView scrolls the cell from the row and column at the given indexes into view, within the view
// showing its row in the window ScrollRowIntoView picks.
func (t *Table[T]) ScrollRowCellIntoView(row, col int) {
	if v := t.claimingViewIn(row, t.anyWindow(), false); v != nil {
		if frame := v.CellFrame(row, col); !frame.Empty() {
			v.ScrollRectIntoView(frame)
		}
	}
}

// IsFiltered returns true if a filter is currently applied, whether by ApplyFilter or by ApplyHierarchicalFilter. While
// a filter is applied, no modifications to the row data should be performed.
func (t *Table[T]) IsFiltered() bool {
	return t.filteredRows != nil
}

// flatFilter reports whether the filter in force is one that shows the rows that passed as a flat list, which is what
// ApplyFilter applies and ApplyHierarchicalFilter does not. Nothing is shown beneath any row while such a filter is
// applied, so the table has no hierarchy to draw, to describe or to change.
func (t *Table[T]) flatFilter() bool {
	return t.filteredRows != nil && !t.hierarchicalFilter
}

// ApplyFilter applies a filter to the data. When a non-nil filter is applied, all rows (recursively) are passed through
// the filter. Only those that the filter returns false for will be visible in the table. When a filter is applied, no
// hierarchy is display and no modifications to the row data should be performed. See ApplyHierarchicalFilter for a
// filter that keeps the hierarchy. A nil filter removes the filter, whichever of the two applied it.
//
// A change of filter changes which rows are shown, not what they show, so it measures only the rows it shows that have
// not been measured since SyncToModel() or SyncRowHeights() last measured them all. See DiscardRowHeights for when what
// they show has changed.
func (t *Table[T]) ApplyFilter(filter func(row T) bool) {
	if filter == nil {
		if t.filteredRows == nil {
			return
		}
		t.keepRowHeights()
		t.clearFilter()
	} else {
		t.keepRowHeights()
		t.collectFilteredRows(t.Model.RootRows(), filter)
		t.hierarchicalFilter = false
		t.filterMatches = nil
		t.filterChildren = nil
		t.filterRoots = nil
	}
	t.finishFilterChange()
}

// ApplyHierarchicalFilter applies a filter to the data the way ApplyFilter does, but keeps the hierarchy: each row the
// filter keeps is shown beneath the rows above it, and every container shown is shown open, whatever its own open
// state, so that the rows that passed are always in view. A row shown only because a row beneath it passed is context
// rather than a match, which IsFilterContextRow reports so that such a row can be drawn differently, though in the same
// room: as with ApplyFilter, a row already measured is not measured again, whether or not it has turned into context.
// The disclosure triangles, the keys that open and close containers and DiscloseRow are all left alone while the filter
// is applied, since the open states they would change have nothing to show for it. A nil filter removes the filter, as
// it does for ApplyFilter. As with ApplyFilter, no modifications to the row data should be performed while the filter
// is applied.
func (t *Table[T]) ApplyHierarchicalFilter(filter func(row T) bool) {
	if filter == nil {
		t.ApplyFilter(nil)
		return
	}
	t.keepRowHeights()
	// The model is asked for its rows only once, since it may build them anew each time it is asked.
	roots := t.Model.RootRows()
	t.collectFilteredRows(roots, filter)
	t.hierarchicalFilter = true
	t.rebuildFilterHierarchy(roots, func(row T) []T { return row.Children() })
	t.finishFilterChange()
}

// IsFilterContextRow returns true if the row is one a hierarchical filter shows only as context: the row did not pass
// the filter itself, but a row beneath it did. It is false for every row while no hierarchical filter is applied.
func (t *Table[T]) IsFilterContextRow(row T) bool {
	return t.hierarchicalFilter && !t.filterMatches[row.ID()]
}

// collectFilteredRows puts every row of the model, whose root rows are given, through the filter and records those that
// passed, in the model's order.
func (t *Table[T]) collectFilteredRows(roots []T, filter func(row T) bool) {
	t.filteredRows = make([]T, 0)
	for _, row := range roots {
		t.applyFilter(row, filter)
	}
}

// clearFilter removes whatever filter is applied.
func (t *Table[T]) clearFilter() {
	t.filteredRows = nil
	t.hierarchicalFilter = false
	t.filterMatches = nil
	t.filterChildren = nil
	t.filterRoots = nil
}

// finishFilterChange brings the table in line with a change to the filter, keeping the rows sorted when the header has
// a sort in force. They are sorted first, so that the table is synced only once.
func (t *Table[T]) finishFilterChange() {
	if h := t.sortHeader(); h != nil && h.HasSort() {
		h.sortRows()
	}
	t.syncToModel()
}

// sortHeader returns the first header among the table's views, or nil if none has one. The headers of a table's views
// share their column headers, and so their sort state.
func (t *Table[T]) sortHeader() *TableHeader[T] {
	if t.header != nil {
		return t.header
	}
	for _, v := range t.views {
		if v.header != nil {
			return v.header
		}
	}
	return nil
}

// rebuildFilterHierarchy derives the rows a hierarchical filter shows from those that passed it. The rows are walked
// from the given roots down through the children childrenOf returns for each container, and come out in that order,
// keeping a row when it passed or when any row beneath it did.
func (t *Table[T]) rebuildFilterHierarchy(roots []T, childrenOf func(row T) []T) {
	t.filterMatches = make(map[tid.TID]bool, len(t.filteredRows))
	for _, row := range t.filteredRows {
		t.filterMatches[row.ID()] = true
	}
	t.filterChildren = make(map[tid.TID][]T)
	t.filterRoots = t.keptFilterRows(roots, childrenOf)
}

// keptFilterRows returns the rows of the list that a hierarchical filter keeps, recording the children kept beneath
// each of them along the way.
func (t *Table[T]) keptFilterRows(rows []T, childrenOf func(row T) []T) []T {
	kept := make([]T, 0, len(rows))
	for _, row := range rows {
		var children []T
		if row.CanHaveChildren() {
			children = t.keptFilterRows(childrenOf(row), childrenOf)
		}
		if t.filterMatches[row.ID()] || len(children) > 0 {
			kept = append(kept, row)
			if len(children) > 0 {
				t.filterChildren[row.ID()] = children
			}
		}
	}
	return kept
}

// removeRowsFromFilter takes the rows and their descendants out of the filtered view, for when they have been moved out
// of the model while a filter is applied.
func (t *Table[T]) removeRowsFromFilter(rows []T) {
	if t.filteredRows == nil {
		return
	}
	t.filteredRows = slices.DeleteFunc(slices.Clone(t.filteredRows), func(row T) bool {
		for _, r := range rows {
			if RowContainsRow(r, row) {
				return true
			}
		}
		return false
	})
	if t.hierarchicalFilter {
		// The rows shown are walked rather than the model, so that they keep the order a sort gave them.
		shown := t.filterChildren
		t.rebuildFilterHierarchy(t.filterRoots, func(row T) []T { return shown[row.ID()] })
	}
}

func (t *Table[T]) applyFilter(row T, filter func(row T) bool) {
	if !filter(row) {
		t.filteredRows = append(t.filteredRows, row)
	}
	if row.CanHaveChildren() {
		for _, child := range row.Children() {
			t.applyFilter(child, filter)
		}
	}
}

// InstallDragSupport installs default drag support into this view of a table, so each view that rows should be dragged
// from needs its own call. This will chain a function to any existing MouseDragCallback. The TableDragData.Table of a
// drag is the view it started in.
func (t *Table[T]) InstallDragSupport(svg *SVG, dataType *uti.DataType, singularName, pluralName string) {
	orig := t.MouseDragCallback
	t.MouseDragCallback = func(where geom.Point, button int, mods mod.Modifiers) bool {
		if orig != nil && orig(where, button, mods) {
			return true
		}
		if dragTableData == nil && button == ButtonLeft && t.HasSelection() && t.IsDragGesture(where) {
			data := &TableDragData[T]{
				Table: t,
				Rows:  t.SelectedRows(true),
			}
			drawable := NewTableDragDrawable(data, svg, singularName, pluralName)
			size := drawable.LogicalSize()
			img, err := NewImageFromDrawing(int(size.Width), int(size.Height), 144, func(c *Canvas) {
				drawable.DrawInRect(c, geom.Rect{Size: size}, nil, nil)
			})
			if err != nil {
				errs.Log(err)
				return true
			}
			where.X -= size.Width / 2
			where.Y -= size.Height / 2
			dragTableData = data
			t.StartDrag(img, where, func() { dragTableData = nil }, drag.Copy|drag.Move, drag.Data{
				Type: dataType,
				Data: []byte{0},
			})
		}
		return true
	}
}

// InstallDropSupport installs default drop support into this view of a table, so each view that should accept drops
// needs its own call. This will replace any existing CanAcceptDropCallback, DragEnteredCallback, DragUpdatedCallback,
// DragExitedCallback, and DropCallback functions. It will also chain a function to any existing DrawOverCallback. The
// shouldMoveDataCallback is called when a drop is about to occur to determine if the data should be moved (i.e. removed
// from the source) or copied to the destination. The willDropCallback is called before the actual data changes are
// made, giving an opportunity to start an undo event, which should be returned. The didDropCallback is called after
// data changes are made and is passed the undo event (if any) returned by the willDropCallback, so that the undo event
// can be completed and posted. The tables these callbacks are handed are views; use SameTable to compare them.
func (t *Table[T]) InstallDropSupport[U any](dataType *uti.DataType, shouldMoveDataCallback func(from, to *Table[T]) bool, willDropCallback func(from, to *Table[T], move bool) *UndoEdit[U], didDropCallback func(undo *UndoEdit[U], from, to *Table[T], move bool)) *TableDrop[T, U] {
	drop := &TableDrop[T, U]{
		Table:                  t,
		DataType:               dataType,
		originalDrawOver:       t.DrawOverCallback,
		shouldMoveDataCallback: shouldMoveDataCallback,
		willDropCallback:       willDropCallback,
		didDropCallback:        didDropCallback,
	}
	t.DrawOverCallback = drop.DrawOverCallback
	t.CanAcceptDropCallback = drop.CanAcceptDropCallback
	t.DragEnteredCallback = drop.DragEnterCallback
	t.DragUpdatedCallback = drop.DragUpdatedCallback
	t.DragExitedCallback = drop.DragExitCallback
	t.DropCallback = drop.DropCallback
	return drop
}

// InstallDropSupport installs default drop support into a table.
//
// Deprecated: Use [Table.InstallDropSupport] instead.
func InstallDropSupport[T TableRowConstraint[T], U any](t *Table[T], dataType *uti.DataType, shouldMoveDataCallback func(from, to *Table[T]) bool, willDropCallback func(from, to *Table[T], move bool) *UndoEdit[U], didDropCallback func(undo *UndoEdit[U], from, to *Table[T], move bool)) *TableDrop[T, U] {
	return t.InstallDropSupport(dataType, shouldMoveDataCallback, willDropCallback, didDropCallback)
}

// CountTableRows returns the number of table rows, including all descendants, whether open or not.
func CountTableRows[T TableRowConstraint[T]](rows []T) int {
	count := len(rows)
	for _, row := range rows {
		if row.CanHaveChildren() {
			count += CountTableRows(row.Children())
		}
	}
	return count
}

// RowContainsRow returns true if 'descendant' is in fact a descendant of 'ancestor'.
func RowContainsRow[T TableRowConstraint[T]](ancestor, descendant T) bool {
	var zero T
	for descendant != zero && descendant != ancestor {
		descendant = descendant.Parent()
	}
	return descendant == ancestor
}

// RequestFocusWithoutScroll requests focus for the table without scrolling to the selection or interaction row.
func (t *Table[T]) RequestFocusWithoutScroll() {
	t.noScrollOnFocus = true
	t.RequestFocus()
	t.noScrollOnFocus = false
}

// FocusCell gives the keyboard focus to the widget in the cell at the given row and column (the cell itself if it is
// focusable, otherwise its first focusable descendant), scrolling the cell into view. The cell is focused in the view
// showing its row in this view's window, or in the window of the first view in one when this view is in none. It
// returns false if the indexes are out of range, no view there shows the row, or the cell has nothing that can take the
// focus. Taking the focus puts the person on that cell: the row becomes the whole of the selection if it was not
// already and the cell cursor lands on the column, so that Escape from the editor hands the focus back to the table on
// the cell that was being edited. See adoptCellIfFocused.
func (t *Table[T]) FocusCell(row, col int) bool {
	t.validateFocusedCell()
	return t.focusCellAt(row, col, true)
}

// FocusedCell returns the row and column of the cell whose widget currently holds the keyboard focus, or -1, -1 if none
// does.
func (t *Table[T]) FocusedCell() (row, col int) {
	t.validateFocusedCell()
	if t.focusedCell == nil {
		return -1, -1
	}
	return t.focusedCellRowIndex, t.focusedCellColumn
}

// ProvideAccessibility describes the table to assistive technologies. Neither the rows nor the cells have panels of
// their own — a cell is borrowed from its row to draw it and handed back again — so each one is described directly,
// as a virtual child. Rows are keyed by their model id rather than by their index, so that an assistive technology's
// notion of a row survives the rows around it being sorted, filtered, inserted or removed.
//
// Only the rows that can be seen are described, plus the ones that are selected and the one holding the cell that has
// the keyboard focus. A table may hold far more rows than it shows; what an assistive technology asks about is what is
// on the screen, what the selection is, and where the focus is.
//
// A view describes only the rows in its own range (see SetDrawRowRange), with their indexes in the whole table, which
// is also what the row count reports. Its row ids belong to the view, so a row that moves to another view is described
// under a new id.
//
// The keyboard focus the table holds is reported on the row the person is on, or, while the cell cursor is on one of
// that row's cells, on the cell itself, so that a screen reader reads out the row as the person moves down it and the
// cell as they move across it.
func (t *Table[T]) ProvideAccessibility(b *AccessibilityBuilder) {
	node := b.Node()
	if node.Role == role.Auto {
		if t.hasHierarchy {
			node.Role = role.Tree
		} else {
			node.Role = axFlatTableRole
		}
	}
	node.Multiselectable = true
	node.RowCount = len(t.rowCache)
	node.ColumnCount = len(t.Columns)
	if h := t.sortHeader(); h != nil {
		// A table and its header are separate panels — the header goes into the column-header slot of the scroll panel
		// whose content is the table — so the header is nowhere within the table's own subtree and nothing else would
		// say that the two belong together. All three platform adapters look here first and fall back to a proximity
		// search that gives up when an ancestor holds more than one table, so a window that puts two tables under one
		// common ancestor would otherwise report no column headers for either of them. A view without a header of its
		// own names the header of another view of the table.
		node.Controls = append(node.Controls, b.IDFor(h))
	}
	// Pressing the table is not activating it; the default behavior would synthesize a click at the center of the
	// table's whole frame, which for a table in a scroll panel lands on a row somewhere near the middle of the model,
	// far from anything that can be seen, and replaces the selection with it.
	node.Actions = node.Actions.Without(accessibility.Press)
	start, end := t.CurrentDrawRowRange()
	if start == end {
		return
	}
	focusedRow := -1
	if t.focusedCell != nil {
		focusedRow = t.focusedCellRowIndex
	}
	// The row the keyboard focus is reported on, which is where the person is. While a cell holds the focus there is
	// nothing to report on a row: the panel inside that cell really does hold it and is described as holding it by the
	// ordinary path, so the table asks for no delegation at all.
	currentRow := -1
	// The column of the cell the cursor is on, when the person has moved into the cells of the row they are on, in
	// which case the focus is reported on that cell rather than on the row.
	currentCol := -1
	if t.focusedCell == nil {
		currentRow, currentCol = t.leadCell()
		if currentRow < 0 {
			currentRow = t.axCurrentRow()
		}
	}
	var currentID accessibility.NodeID
	// The titles the rows are named with, which are the same for every row and cost a walk of the header's column
	// header for each one, so they are gathered once here rather than once per column per row described.
	titles := t.axColumnTitles()
	reach := axReach(b.VisibleRect())
	// The rows are walked in order, accumulating the y coordinate as their heights go by, since asking each row where
	// it is would walk the rows before it all over again. Nothing is described until the walk reaches the rows worth
	// describing, and it stops as soon as none can be left, so what a description costs is bounded by what is on the
	// screen and what is selected rather than by the size of the model — but the rows above the view port are still
	// stepped over one at a time, since neither this nor the draw path keeps the running heights that would let the
	// first visible row be found by search, and a table scrolled to the bottom of a million rows pays for that walk on
	// every description. Stepping over a row costs an addition, a comparison and, while anything is selected, a map
	// lookup.
	rect := t.ContentRect(false)
	described := 0
	// An upper bound on how many selected rows are still to come. It counts any rows the selection holds that are no
	// longer showing as well, which costs the walk nothing but its early exit.
	selectedLeft := len(t.selMap)
	// The top of the most recent row seen at each depth, which is where the ancestors of a row described out of
	// sequence sit: a row's ancestors are always the last rows seen above it at each shallower depth. A table whose
	// rows cannot have children has no ancestors to describe and does not pay for any of this.
	var depthTops []float32
	// The last row described, so that a row arriving without the one before it can bring its ancestors with it.
	last := -1
	// What the rows are described from, which the application's code run for a cell may sync or change. Only describing
	// a row, which makes it the last, runs that code, so the rows stepped over are not checked.
	cache := t.rowCache
	columns := slices.Clone(t.Columns)
	for row := start; row < end; row++ {
		entry := &t.rowCache[row]
		rect.Height = entry.height
		if t.hasHierarchy {
			for len(depthTops) <= entry.depth {
				depthTops = append(depthTops, rect.Y)
			}
			depthTops[entry.depth] = rect.Y
		}
		selected := selectedLeft > 0 && t.IsRowSelected(row)
		if selected {
			selectedLeft--
		}
		outOfSequence := t.hasHierarchy && last != row-1
		switch {
		case rect.Intersects(reach), row == focusedRow:
			if outOfSequence {
				t.axAddRowAncestors(b, row, depthTops, titles)
			}
			id := t.axAddRow(b, row, rect, false, titles)
			if row == currentRow {
				currentID = id
			}
			last = row
		case row == currentRow:
			// The row the focus is to be reported on is described however far out of sight it is within the view and
			// whatever the cap on selected rows has reached: it is where the person is. It is not counted against that
			// cap, so the rest of the selection is described exactly as much as it would have been without it.
			if outOfSequence {
				t.axAddRowAncestors(b, row, depthTops, titles)
			}
			// A row nobody can see is described as itself and nothing more, except while the cell cursor is on one of
			// its cells: the cell the focus is to be reported on has to exist for the focus to be handed to it, and
			// nothing but a full description builds the cells.
			currentID = t.axAddRow(b, row, rect, currentCol < 0, titles)
			last = row
		case selected && described < axMaxSelectedRows:
			if outOfSequence {
				t.axAddRowAncestors(b, row, depthTops, titles)
			}
			t.axAddRow(b, row, rect, true, titles)
			last = row
			described++
		}
		if last == row && (t.rowCacheReplaced(cache) || t.columnsChanged(columns)) {
			// Going on would describe the table as it was before the change; the redraw has it described afresh.
			t.MarkForRedraw()
			return
		}
		rect.Y += rect.Height
		if t.ShowRowDivider {
			rect.Y++
		}
		if rect.Y > reach.Bottom() && row >= focusedRow && row >= currentRow &&
			(selectedLeft <= 0 || described >= axMaxSelectedRows) {
			// Every row from here down starts below the reach, so none of them can be seen; the focused row and the
			// row the person is on have gone by; and either the selection holds nothing further or as much of it as
			// will be described has been.
			break
		}
	}
	if currentID != 0 {
		// The keyboard focus the table holds is reported on the row the person is on, which is where every native
		// table puts it and the only thing a screen reader follows: a container that keeps the focus to itself and says
		// nothing but "the selection changed" leaves the reader where it was. The table keeps the focus when there is
		// no current row, as a native table with nothing selected does. See AccessibilityBuilder.FocusChild, which
		// refuses the delegation unless the table really is the panel holding the focus.
		//
		// While the cell cursor is on one of that row's cells, the focus goes to the cell instead: the person has moved
		// across into it and a screen reader follows the focus, so a cursor that moved without the focus moving with it
		// would be a cursor nothing read out. The cell was described along with the rest of the row just now, so it is
		// looked up under the key it was described with; a cell that somehow was not described leaves the focus on the
		// row, which is where the person is standing anyway.
		if currentCol >= 0 {
			// The virtual ids are kept across descriptions so that an assistive technology's notion of a cell
			// survives one, which means the map can answer with an id handed out for a snapshot before this one — a
			// cell that was described then and is not now. Only an id this snapshot really holds a node for can be
			// handed the focus; anything else would name a node that does not exist in the tree being published.
			if cellID := b.existingVirtualID(accessibility.CellKey{
				Row: t.rowCache[currentRow].row.ID(),
				Col: currentCol,
			}); cellID != 0 && b.snapshot.tree.Nodes[cellID] != nil {
				currentID = cellID
			}
		}
		b.FocusChild(currentID)
	}
}

// axAddRowAncestors describes the rows a row hangs beneath, for a row that is being described although the row before
// it was not.
//
// An assistive technology reads the nesting of a table's rows from their levels and the order they arrive in: the rows
// disclosed by a container are the ones after it with a deeper level, up to the next row at the container's own level.
// So a row that turned up without its container — one described only because it is selected, or the first row of what
// can be seen — would be read as disclosed by whatever container came before it instead, which is the wrong row
// whenever the two belong to different parts of the model. Bringing its ancestors along keeps the flat list honest;
// they are described as the rows they are, with nothing in them, exactly as any other row that cannot be seen is.
//
// depthTops holds the top of the most recent row seen at each depth, which is where each of the ancestors this view
// shows sits, and titles holds what each column is called, as axAddRow takes them. An ancestor above this view's range
// is placed where a view in this view's window shows it, or else stacked with any others like it just above this view's
// first row, the outermost highest.
func (t *Table[T]) axAddRowAncestors(b *AccessibilityBuilder, row int, depthTops []float32, titles []string) {
	var chain []int
	for parent := t.rowCache[row].parent; parent >= 0 && parent < len(t.rowCache); parent = t.rowCache[parent].parent {
		chain = append(chain, parent)
	}
	start, _ := t.CurrentDrawRowRange()
	above, _ := t.rowTop(start)
	rect := t.ContentRect(false)
	frames := make([]geom.Rect, len(chain))
	for i, ancestor := range chain {
		rect.Height = t.rowCache[ancestor].height
		if ancestor < start {
			if v := t.claimingViewIn(ancestor, t.Window(), false); v != nil && v != t {
				frames[i] = v.RectTo(v.RowFrame(ancestor), t.AsPanel())
				continue
			}
			above -= rect.Height
			if t.ShowRowDivider {
				above--
			}
			rect.Y = above
		} else if depth := t.rowCache[ancestor].depth; depth < len(depthTops) {
			rect.Y = depthTops[depth]
		}
		frames[i] = rect
	}
	for i := len(chain) - 1; i >= 0; i-- {
		// An ancestor that has already been described is left where it is: adding it again would list it among the
		// table's children twice, which is what every position counted out of that list would then be wrong about.
		t.axAddRow(b, chain[i], frames[i], true, titles)
	}
}

// columnLeft returns the x coordinate at which the given column begins, in the table's own coordinates.
func (t *Table[T]) columnLeft(col int) float32 {
	var insets geom.Insets
	if border := t.Border(); border != nil {
		insets = border.Insets()
	}
	x := insets.Left + t.leadingColumnDividerWidth()
	for c := range col {
		x += t.Columns[c].Current
		if t.ShowColumnDivider && (t.ShowLastColumnDivider || c < len(t.Columns)-1) {
			x++
		}
	}
	return x
}

// disclosureFrameAtY returns the frame of the disclosure triangle drawn for the row whose top is at y, in the table's
// own coordinates, or an empty rect when the row is drawn without one. It is the arithmetic DefaultDraw places the
// triangle with, so that what an assistive technology is told can be pressed is what a person can click.
func (t *Table[T]) disclosureFrameAtY(row int, y float32) geom.Rect {
	hierarchyIndent := t.CurrentHierarchyIndent()
	if hierarchyIndent <= 0 || t.hierarchicalFilter || !t.rowCache[row].row.CanHaveChildren() {
		return geom.Rect{}
	}
	col := -1
	for c := range t.Columns {
		if t.Columns[c].ID == t.HierarchyColumnID {
			col = c
			break
		}
	}
	if col < 0 {
		return geom.Rect{}
	}
	const disclosureIndent = 2
	size := min(hierarchyIndent, t.MinimumRowHeight) - disclosureIndent*2
	if size <= 0 {
		return geom.Rect{}
	}
	cellRect := geom.NewRect(t.columnLeft(col), y, t.Columns[col].Current, t.rowCache[row].height).Inset(t.Padding)
	return geom.NewRect(cellRect.X+hierarchyIndent*float32(t.rowCache[row].depth)+disclosureIndent,
		cellRect.Y+(t.MinimumRowHeight-size)/2, size, size)
}

// axDisclosureKey is the key under which the disclosure triangle of a row is described.
type axDisclosureKey struct {
	Row tid.TID
}

// axAddRow describes one row of the table, along with each of its cells. rect is the row's frame in the table's own
// coordinates, and titles holds what each column is called, for naming the row from; see axColumnTitles.
//
// A row described with nameOnly is described as itself and nothing more: what it is, where it is, and whether it is
// selected, open or can be opened, without the disclosure triangle and the cells beneath it. That is what is left of a
// row nobody can see — one described because the selection holds it, or because a row further down hangs beneath it —
// and it is all an assistive technology asks of such a row, since what it does with the selection is read out what is
// in it. Building the rest would mean asking the model for a panel per column, laying each one out and walking it,
// over and over: several hundred panels on every description of a table where everything has just been selected.
//
// The node id of the row is returned, or zero when nothing was added — which is what a row that has already been
// described during this description answers with — and is what ProvideAccessibility reports the keyboard focus on for
// the current row.
func (t *Table[T]) axAddRow(b *AccessibilityBuilder, row int, rect geom.Rect, nameOnly bool,
	titles []string,
) accessibility.NodeID {
	entry := t.rowCache[row]
	id := entry.row.ID()
	depth := entry.depth
	selected := t.IsRowSelected(row)
	// A container is only something that expands while the table is showing a hierarchy at all. Under a flat filter it
	// is not: nothing is shown beneath it, the table draws it without a disclosure triangle, and it is described as the
	// plain row it appears as. See SyncToModel.
	expandable := t.hasHierarchy && entry.row.CanHaveChildren()
	expanded := expandable && t.isRowDisclosed(entry.row)
	// A hierarchical filter shows every container it kept as open, whatever the container's own open state, so the row
	// is reported as expanded but is not offered for opening and closing, exactly as the disclosure triangle is drawn
	// open but given no hit rect and the keys that would change the open states are left alone.
	toggleable := expandable && !t.hierarchicalFilter
	name := t.axRowName(entry.row, titles)
	rowID := b.AddVirtualChild(id, func(n *accessibility.Node) {
		n.Role = role.Row
		n.Name = name
		n.Bounds = rect
		n.Level = depth + 1
		n.RowIndex = row
		n.Selectable = true
		n.Selected = selected
		n.Expandable = expandable
		n.Expanded = expanded
		// The rows are where the keyboard focus within a table is, as they are in a native one: the table reports the
		// focus it holds on the row the person is on, and an assistive technology asking for the focus to be put on
		// another row is asking to move to it, which selects it. See PerformAccessibilityAction.
		n.Focusable = true
		n.Actions = n.Actions.With(accessibility.Select, accessibility.AddToSelection,
			accessibility.RemoveFromSelection, accessibility.ScrollIntoView, accessibility.Focus)
		if toggleable {
			n.Actions = n.Actions.With(accessibility.Expand, accessibility.Collapse)
		}
		if t.DoubleClickCallback != nil {
			// Pressing a row is opening it, which is what a double-click and the Return key stand for, so it is offered
			// only when there is something for it to do.
			n.Actions = n.Actions.With(accessibility.Press)
		}
		if t.offersContextMenu() {
			// Each row and each cell offers the table's menu, which a request opens for the row; see
			// axShowRowContextMenu.
			n.Actions = n.Actions.With(accessibility.ShowContextMenu)
		}
	})
	if rowID == 0 || nameOnly {
		return rowID
	}
	// The triangle that opens and closes a row is drawn by the table rather than by any cell, so it is described here
	// as the row's first child: something a screen reader can land on and press, as a person can click it.
	if frame := t.disclosureFrameAtY(row, rect.Y); !frame.Empty() {
		b.AddVirtualChildOf(rowID, axDisclosureKey{Row: id}, func(n *accessibility.Node) {
			n.Role = role.DisclosureTriangle
			n.Name = i18n.Text("Disclosure Triangle")
			n.Bounds = frame
			n.RowIndex = row
			n.Pressed = expanded
			n.Expandable = true
			n.Expanded = expanded
			n.Actions = n.Actions.With(accessibility.Press, accessibility.Toggle, accessibility.Expand,
				accessibility.Collapse, accessibility.ScrollIntoView)
		})
	}
	// What the cells are described from, which the application's code run for a cell may sync or change.
	cache := t.rowCache
	columns := slices.Clone(t.Columns)
	for col := range t.Columns {
		frame := t.cellFrameAtY(row, col, rect.Y)
		text := axCellText(entry.row, col)
		key := accessibility.CellKey{Row: id, Col: col}
		cellID := b.AddVirtualChildOf(rowID, key, func(n *accessibility.Node) {
			n.Role = role.Cell
			n.Name = text
			n.Bounds = frame
			n.RowIndex = row
			n.ColumnIndex = col
			// A cell is where the person is whenever the cell cursor is on it, so it is somewhere the keyboard focus
			// can be reported and somewhere an assistive technology can ask to be put: doing so moves the cursor onto
			// that cell, exactly as the arrow keys would. See PerformAccessibilityAction and SetLeadCell.
			n.Focusable = true
			n.Actions = n.Actions.With(accessibility.ScrollIntoView, accessibility.Focus)
			if t.offersContextMenu() {
				n.Actions = n.Actions.With(accessibility.ShowContextMenu)
			}
		})
		if cellID == 0 {
			continue
		}
		// Whatever the row hands back for the cell — a check box, a button, a field, a wrapper full of labels — is
		// described within it, attached and laid out for the moment exactly as it is for drawing. A cell with content
		// of its own to describe has no need of the sort text as a name on top of that; a cell whose content amounts to
		// nothing keeps it.
		cell := t.cell(row, col)
		t.installCell(cell, frame)
		b.addCellPanel(cellID, key, cell, cell == t.focusedCell)
		t.uninstallCell(cell, row, col)
		if content := b.snapshot.tree.UnignoredChildren(cellID); len(content) != 0 {
			cellNode := b.snapshot.tree.Nodes[cellID]
			cellNode.Name = ""
			// A screen reader moving through a table treats the cell as the unit: it presses the cell, and it reports a
			// change by reading the cell's value again. So a cell whose content can be pressed offers the press itself
			// and passes it on (see axActOnCellContent), and a cell holding a single widget with a state reports that
			// state as its own value, so that a change to it is a change to the cell.
			for _, action := range []accessibility.Action{accessibility.Press, accessibility.Toggle} {
				if axDescendantOffers(b.snapshot.tree, cellID, action) {
					cellNode.Actions = cellNode.Actions.With(action)
				}
			}
			if len(content) == 1 {
				single := b.snapshot.tree.Node(content[0])
				cellNode.Value = axContentValue(single)
				// A cell holding one check box carries its check state as well as the words for it. The cell offers the
				// toggle, and a screen reader standing on the cell — which is where the cell cursor puts it — takes a
				// cell that can be toggled for a check box and reads the state off the cell itself: Orca does exactly
				// that, and a cell with the toggle but no state would be read as never checked. The state changes with
				// the check box's, so a toggle is reported on the cell the way the value already is.
				if single != nil && single.HasCheck {
					cellNode.HasCheck = true
					cellNode.Checked = single.Checked
				}
			}
		}
		if t.rowCacheReplaced(cache) || t.columnsChanged(columns) {
			break // ProvideAccessibility then leaves the table to the next description.
		}
	}
	return rowID
}

// axRowName returns what a row is called: the whole of it, column by column, which is what a person moving through the
// rows needs to hear. A native table reads out the whole row as the person arrows down it — Explorer, Outlook and
// Orca's full-row setting all do — since the row is what they moved to, and the columns beyond the first are what tell
// one row from another.
//
// The first column stands on its own, as the thing the row is: it is the column a table is sorted and named by, and a
// title in front of it would be the column header announced ahead of every row. Each column after it is announced with
// its header's title in front of its value, so that a date or a size is heard as what it is rather than as a bare
// number — "report.docx, Modified 9/1/2024, Size 35 KB" — and with nothing in front of it when the table has no header
// to take a title from. A column holding nothing for this row is left out entirely rather than read as a title with
// silence after it.
func (t *Table[T]) axRowName(row T, titles []string) string {
	if len(t.Columns) == 0 {
		// A table with no columns has nothing to ask the row for. Asking anyway would have the model produce the data
		// of a column that does not exist.
		return ""
	}
	var buffer strings.Builder
	buffer.WriteString(axCellText(row, 0))
	for col := 1; col < len(t.Columns); col++ {
		text := axCellText(row, col)
		if text == "" {
			continue
		}
		if buffer.Len() != 0 {
			// The columns are run together as a list, and what separates the items of a list is a locale's business:
			// a comma and a space in English, an ideographic comma with no space after it elsewhere.
			buffer.WriteString(i18n.Text(", "))
		}
		var title string
		if col < len(titles) {
			title = titles[col]
		}
		if title != "" {
			// The title goes in front of the value in English — "Size 35 KB" — but which of the two a locale says
			// first, and what it puts between them, is the locale's to decide, which is what the positions in the key
			// are for.
			buffer.WriteString(i18n.Text("%[1]s %[2]s", title, text))
			continue
		}
		buffer.WriteString(text)
	}
	return buffer.String()
}

// axCellText returns the words an assistive technology is given for a cell: what the row says they are when it says
// so (see TableRowAccessibleText), and otherwise the cell's sort text.
func axCellText[T TableRowConstraint[T]](row T, col int) string {
	if accessible, ok := any(row).(TableRowAccessibleText); ok {
		return accessible.CellDataForAccessibility(col)
	}
	return row.CellDataForSort(col)
}

// axColumnTitles returns what each of the table's columns is called, by column index, as axRowName names a row from
// them. They are the same for every row and each one costs a walk of the header's column header, so a description
// gathers them once and hands them to every row it describes. The first column's entry is left empty: a row's name
// starts with that column's value on its own, so its title is never asked for.
func (t *Table[T]) axColumnTitles() []string {
	titles := make([]string, len(t.Columns))
	for col := 1; col < len(t.Columns); col++ {
		titles[col] = t.axColumnTitle(col)
	}
	return titles
}

// axColumnTitle returns the title of a column, which is what the column header standing over it is called, or an empty
// string when no view of the table has a header attached or the header has no column header for that column. The
// columns themselves carry no titles: a title is something a header shows, and a table without one shows none.
func (t *Table[T]) axColumnTitle(col int) string {
	h := t.sortHeader()
	if h == nil || col < 0 || col >= len(h.ColumnHeaders) {
		return ""
	}
	panel := h.ColumnHeaders[col].AsPanel()
	return axColumnHeaderName(panel, axLabelOf(panel))
}

// axContentValue returns the value a cell reports for the one widget it holds: the state of a check box or radio
// button in words, otherwise the widget's own value, textual or numeric.
func axContentValue(n *accessibility.Node) string {
	switch {
	case n == nil:
		return ""
	case n.HasCheck:
		switch n.Checked {
		case check.On:
			return i18n.Text("Checked")
		case check.Mixed:
			return i18n.Text("Mixed")
		default:
			return i18n.Text("Unchecked")
		}
	case n.Value != "":
		return n.Value
	case n.HasNumber:
		return strconv.FormatFloat(n.Number, 'g', -1, 64)
	default:
		return ""
	}
}

// axDescendantOffers reports whether any node beneath the given one advertises the action.
func axDescendantOffers(tree *accessibility.Tree, id accessibility.NodeID, action accessibility.Action) bool {
	for _, child := range tree.UnignoredChildren(id) {
		if n := tree.Node(child); n != nil && (n.Actions.Has(action) || axDescendantOffers(tree, child, action)) {
			return true
		}
	}
	return false
}

// PerformAccessibilityAction carries out a request from an assistive technology aimed at one of the rows or cells
// described by ProvideAccessibility, which arrives as the key that row or cell was described under; acting on a cell
// acts on the row it belongs to, apart from scrolling, which brings the cell itself into view. Selecting a row also
// scrolls it into view, as the arrow keys do, since an assistive technology moving through the rows selects each one as
// it goes and expects to see where it has got to. Pressing a row opens it, which is the gesture a double-click and the
// Return key stand for. Putting the focus on a row moves the person onto it: the table takes the keyboard focus and the
// row becomes the whole of the selection, exactly as an arrow key onto that row would leave things, since the selection
// is where a table's cursor is. Putting it on a cell does the same and then puts the cell cursor on that cell, which is
// where the left and right arrows would have taken the person; the table is still the one tab stop, and the focus it
// takes is reported on the cell rather than on a panel of its own. Asking a row or a cell for the contextual menu opens
// the table's menu for the row, with the cell cursor on the cell or at row level; see axShowRowContextMenu. A request
// aimed at the table itself is left to the default behavior.
func (t *Table[T]) PerformAccessibilityAction(req accessibility.ActionRequest) bool {
	var id tid.TID
	col := -1
	switch key := req.Key.(type) {
	case tid.TID:
		id = key
	case accessibility.CellKey:
		id = key.Row
		col = key.Col
	case axCellPanelKey:
		return t.axPerformInCell(key, req)
	case axDisclosureKey:
		return t.axActOnDisclosure(key, req)
	default:
		return false
	}
	row := t.axRowIndexForID(id)
	if row < 0 {
		return false
	}
	if col >= 0 && (req.Action == accessibility.Press || req.Action == accessibility.Toggle) {
		return t.axActOnCellContent(row, col, req, true)
	}
	switch req.Action {
	case accessibility.Press:
		if t.DoubleClickCallback == nil {
			return false
		}
		// Both of the gestures this stands for act on the selection: a double-click has already selected the row with
		// its first click, and the Return key runs against whatever is selected. So the row is selected first when it
		// was not already, with the person put on it as the click would, and the callback then finds what it expects.
		if !t.IsRowSelected(row) {
			t.axSelectOnly(id, -1)
		}
		SafeCall(t.DoubleClickCallback)
	case accessibility.Select:
		// The person is put on the row, at row level unless they are on one of its cells already, since an assistive
		// technology re-selects the row it is on (see axSelectOnly).
		leadRow, leadCol := t.leadCell()
		if leadRow != row {
			leadCol = -1
		}
		t.axSelectOnly(id, leadCol)
		// The row is looked up again, since the SelectionChangedCallback axSelectOnly runs may have changed the rows.
		if row = t.rowIndexSince(id, row); row >= 0 {
			t.ScrollRowIntoView(row)
		}
		t.followLead()
	case accessibility.AddToSelection:
		if !t.IsRowSelected(row) {
			// A row that is already in the selection has nothing to be added to it. SelectByIndex would tell the
			// application its selection had changed regardless, and an assistive technology acts on the row it is
			// already on often enough — landing on it, then acting on it — that an application would set about whatever
			// it does on a change to the selection over and over. The mouse path counts the same way.
			t.SelectByIndex(row)
		}
		// The row is looked up again, since the SelectionChangedCallback SelectByIndex runs may have changed the rows.
		if row = t.rowIndexSince(id, row); row >= 0 {
			t.ScrollRowIntoView(row)
		}
		t.followLead()
	case accessibility.RemoveFromSelection:
		if t.IsRowSelected(row) {
			// As above: a row that is not selected has nothing to be taken out of the selection, and the row is left
			// exactly as it was asked to be.
			t.DeselectByIndex(row)
		}
	case accessibility.Focus:
		// Putting the focus on a row is moving onto that row, and putting it on a cell is moving onto that cell of it,
		// which is what the arrow keys do: the row becomes the whole of the selection either way, and the cell cursor
		// lands on the named cell or goes back to row level for a row.
		if !t.SetLeadCell(row, col) {
			return false
		}
		// The row is looked up again, since the SelectionChangedCallback SetLeadCell runs may have changed the rows.
		if row = t.axRowIndexForID(id); row < 0 {
			return false
		}
		// The focus goes to the view showing the row in this view's window (see anyWindow) that can take it, since the
		// focus of another window is not the person's to move and asking a view that cannot take it would take it away
		// altogether.
		wnd := t.anyWindow()
		if wnd == nil {
			return false
		}
		v := t.claimingViewIn(row, wnd, true)
		if v == nil {
			return false
		}
		v.RequestFocusWithoutScroll()
		if !v.Is(wnd.CurrentFocus()) {
			// A focus request that did not leave the focus where it said it would must be reported as refused rather
			// than as carried out, exactly as axDispatchAction checks for a real panel: the window may decline it.
			return false
		}
	case accessibility.Expand:
		return t.axSetRowOpen(row, true)
	case accessibility.Collapse:
		return t.axSetRowOpen(row, false)
	case accessibility.ScrollIntoView:
		if col >= 0 && col < len(t.Columns) {
			t.ScrollRowCellIntoView(row, col)
		} else {
			t.ScrollRowIntoView(row)
		}
	case accessibility.ShowContextMenu:
		return t.axShowRowContextMenu(id, col)
	default:
		return false
	}
	return true
}

// axShowRowContextMenu opens the table's contextual menu for an assistive technology on behalf of the row with the
// given id, or of a cell of it when col is not negative: the table takes the focus when it can hold it, since the
// menu's commands act on whatever holds it, selectRowForContextMenu readies the row as a right-click would, and the
// cell cursor goes to the cell, or to row level. The menu opens beneath the row or cell, scrolled into view, or at
// DefaultContextMenuAnchor when no view in the table's window shows the row. Refused, with nothing changed, when
// axMayShowContextMenu says so. A mouse button still held is released first, since a native menu's tracking loop would
// swallow its release, and before the row is readied, since the release may narrow the selection or change the rows.
// The row is looked up only once the focus has moved, since a Field in the focused cell may commit on losing it and
// rebuild the rows, again after it is readied, since a SelectionChangedCallback may change the rows too, and again once
// the view showing it has taken the focus, the menu then opening in whichever view shows it; whether the menu may still
// open is asked again after each step as well.
func (t *Table[T]) axShowRowContextMenu(id tid.TID, col int) bool {
	if !axMayShowContextMenu(t.AsPanel()) {
		return false
	}
	if wnd := t.Window(); wnd != nil {
		wnd.endPressesForContextMenu()
		if !axMayShowContextMenu(t.AsPanel()) {
			return false
		}
	}
	if t.Focusable() {
		t.RequestFocusWithoutScroll()
		if !axMayShowContextMenu(t.AsPanel()) {
			return false
		}
	}
	row := t.axRowIndexForID(id)
	if row < 0 {
		return false
	}
	if col >= len(t.Columns) {
		col = -1
	}
	t.selectRowForContextMenu(row, col)
	if row = t.axRowIndexForID(id); row < 0 || !axMayShowContextMenu(t.AsPanel()) {
		return false
	}
	// A SelectionChangedCallback may have cut the columns back, which leaves the cursor on the last one (see leadCell).
	col = min(col, len(t.Columns)-1)
	// The menu opens over the row in the view showing it, which takes the focus as this one would have, or at this
	// view's default anchor when no view in its window shows the row.
	v := t.rowViewIn(row, t.Window())
	if v == nil {
		return t.ShowContextMenu(t.DefaultContextMenuAnchor())
	}
	if v != t {
		if v.Focusable() {
			v.RequestFocusWithoutScroll()
		}
		if row = t.axRowIndexForID(id); row < 0 {
			return false
		}
		// Taking the focus may have moved the row to another view as well, which shows the menu without being handed
		// the focus in turn.
		if v = t.rowViewIn(row, t.Window()); v == nil {
			return t.ShowContextMenu(t.DefaultContextMenuAnchor())
		}
		if !axMayShowContextMenu(v.AsPanel()) {
			return false
		}
		// Taking the focus may also have cut the columns back, which leaves the cursor on the last one (see leadCell).
		col = min(col, len(t.Columns)-1)
	}
	var frame geom.Rect
	if col >= 0 {
		t.ScrollRowCellIntoView(row, col)
		frame = v.CellFrame(row, col)
	} else {
		t.ScrollRowIntoView(row)
		frame = v.RowFrame(row)
	}
	return v.ShowContextMenu(geom.NewPoint(frame.X, frame.Bottom()))
}

// selectRowForContextMenu readies the row at the given index for the contextual menu about to open over it and makes it
// the lead row, with the cell cursor in column col, or at row level for -1. An unselected row becomes the whole of the
// selection, as a left-click would make it; a selected one keeps the rest of the selection for the menu to act on.
func (t *Table[T]) selectRowForContextMenu(row, col int) {
	id := t.rowCache[row].row.ID()
	if t.IsRowSelected(row) {
		t.setLead(id)
		t.setLeadColumn(col)
	} else {
		t.axSelectOnly(id, col)
	}
}

// ContextMenuPressed implements ContextMenuPressHandler: the table takes the focus without scrolling, when it can hold
// it, and readies the row under the pointer whatever the modifiers (see selectRowForContextMenu), with the cell cursor
// at row level. The press is asked back should it become a drag, so that a right-drag does what it would on a table
// without a menu, except while a modifier is down, since DefaultMouseDown would then toggle or extend the selection
// just made.
func (t *Table[T]) ContextMenuPressed(where geom.Point, mods mod.Modifiers) bool {
	if t.Focusable() {
		t.RequestFocusWithoutScroll()
	}
	if row := t.OverRow(where.Y); row != -1 {
		t.selectRowForContextMenu(row, -1)
		t.MarkForRedraw()
	}
	return mods&mod.NonSticky == 0
}

// contextMenuOwnerWithin implements contextMenuOwnerResolver for a widget in the cell under the given point that offers
// a contextual menu of its own; see findCellContextMenuOwner. The table takes the focus first, when it can hold it,
// unless the press lies within the focused cell, as DefaultMouseDown does: the panel losing the focus may commit and
// change the rows, and the cell to look in is the one under the pointer once it has. A focused cell holding another
// window's focus is released first, as DefaultMouseDown releases it. The widget, or its first focusable child, is then
// given the focus, unless the focus is already within the widget, so that the cell stays attached as the focused cell
// until the release opens the menu. Returns nil, leaving the press to the table, when there is no such widget or the
// widget is not within the focused cell afterwards.
func (t *Table[T]) contextMenuOwnerWithin(where geom.Point) *Panel {
	t.validateFocusedCell()
	wnd := t.Window()
	if wnd == nil {
		return nil
	}
	row, col := t.OverRow(where.Y), t.OverColumn(where.X)
	inFocusedCell := t.focusedCell != nil && row == t.focusedCellRowIndex && col == t.focusedCellColumn
	if inFocusedCell && t.focusedCell.Window() != wnd {
		t.releaseFocusedCell(true)
		inFocusedCell = false
	}
	if !inFocusedCell && t.Focusable() {
		t.RequestFocusWithoutScroll()
	}
	var owner *Panel
	t.findCellContextMenuOwner(where, func(_, menuOwner, target *Panel) {
		owner = menuOwner
		if !panelContains(owner, wnd.CurrentFocus()) {
			wnd.SetFocus(target)
		}
	})
	if owner == nil || t.focusedCell == nil || !panelContains(t.focusedCell, owner) {
		// The focus did not arrive or did not stay, so the cell was handed back to its row.
		return nil
	}
	return owner
}

// offersContextMenuWithin implements contextMenuOwnerResolver: it reports whether findCellContextMenuOwner finds a
// widget under the given point, without changing the focus or the selection.
func (t *Table[T]) offersContextMenuWithin(where geom.Point) bool {
	t.validateFocusedCell()
	if t.Window() == nil {
		return false
	}
	return t.findCellContextMenuOwner(where, func(_, _, _ *Panel) {})
}

// findCellContextMenuOwner finds the widget whose contextual menu a right press at the given point is for: the panel
// under it within its cell, when that panel itself offers one, along with the panel that must hold the focus to keep
// the cell attached until the menu opens, the widget itself when it can take the focus and otherwise its first
// focusable child. When there is one, found is called with the installed cell, the widget and that panel, and true is
// returned; the cell is then uninstalled through uninstallCellForRow, since found may move the focus. Nothing is found:
//
//   - outside every cell's frame, in a hidden cell, or when the panel under the point offers no menu;
//   - for a widget that cannot take the focus and holds nothing that can, since its cell would be handed back before
//     the release;
//   - outside the widget's content rect, where Window.mouseUp would open nothing;
//   - for a widget the row does not hand back when asked for the cell again, as a draw between the press and the
//     release asks: one the row builds afresh on every call, a wrapper built afresh around the panel to focus, or a
//     child of a memoized cell rebuilt on every call. The draw would detach the widget before the release, which would
//     then open nothing at all. A fresh wrapper around a memoized widget is not refused, since the widget moves into
//     each new wrapper and the newest one is adopted as the focused cell as soon as it is handed back.
func (t *Table[T]) findCellContextMenuOwner(where geom.Point, found func(cell, owner, target *Panel)) bool {
	row := t.OverRow(where.Y)
	col := t.OverColumn(where.X)
	if row == -1 || col == -1 {
		return false
	}
	rect := t.CellFrame(row, col)
	if !where.In(rect) {
		return false
	}
	id := t.rowCache[row].row.ID()
	cell := t.cell(row, col)
	if cell.Hidden || !cell.HasInSelfOrDescendants(func(p *Panel) bool { return p.ContextMenuCallback != nil }) {
		return false
	}
	t.installCell(cell, rect)
	local := where.Sub(rect.Point)
	owner := cell.PanelAt(local)
	if !owner.offersContextMenu() {
		owner = nil
	}
	target := owner
	if owner != nil {
		if !target.Focusable() {
			target = owner.FirstFocusableChild()
		}
		if target == nil || !cell.PointTo(local, owner).In(owner.ContentRect(true)) {
			owner = nil
		}
	}
	if owner != nil {
		// Asked again as a draw would ask, so that a widget the draw would replace is refused before being given the
		// focus.
		if again := t.cell(row, col); !panelContains(again, owner) {
			owner = nil
		} else if again != cell {
			t.uninstallCell(cell, row, col)
			cell = again
			t.installCell(cell, rect)
		}
	}
	if owner == nil {
		t.uninstallCell(cell, row, col)
		return false
	}
	found(cell, owner, target)
	t.uninstallCellForRow(cell, id, col)
	return true
}

// uninstallCellForRow detaches a cell that installCell attached for the row with the given id, as uninstallCell does,
// once the focus may have been moved into it. The row is looked up again by its id, since the panel that lost the
// focus may have rebuilt or re-sorted the rows, and a cell adopted at the row's old index would be tracked under
// whichever row is there now. When the row is gone, the focus, if within the cell, is handed back to the table. When a
// row that builds a fresh wrapper around a memoized widget on every call has handed back a new one meanwhile, moving
// the widget out of the cell given here, the focus is on a panel that cannot reach its window, so the row is asked for
// the cell again, which adopts the newest wrapper; see adoptCellIfFocused. The focused cell is validated last, since
// adopting a cell selects its row and a SelectionChangedCallback may change the rows too. The caller then finds the
// cell that holds the focus, if one does, in t.focusedCell.
func (t *Table[T]) uninstallCellForRow(cell *Panel, id tid.TID, col int) {
	row := t.axRowIndexForID(id)
	if row < 0 {
		if wnd := t.Window(); wnd != nil && panelContains(cell, wnd.focus) {
			t.RequestFocusWithoutScroll()
		}
		t.uninstallCell(cell, row, col)
		t.validateFocusedCell()
		return
	}
	t.uninstallCell(cell, row, col)
	if t.focusedCell != cell {
		if wnd := t.Window(); wnd != nil && wnd.focus != nil && wnd.focus.Window() == nil {
			t.cell(row, col)
		}
	}
	t.validateFocusedCell()
}

// ContextMenuAnchor implements ContextMenuAnchorer, returning the point beneath the row the person is on, or beneath
// the cell the cell cursor is on, scrolled into view first, in this view's coordinates whichever view shows the row.
// With nothing selected, or with no view in this view's window showing the row, it returns DefaultContextMenuAnchor.
func (t *Table[T]) ContextMenuAnchor() geom.Point {
	row := t.axCurrentRow()
	if row < 0 {
		return t.DefaultContextMenuAnchor()
	}
	v := t.rowViewIn(row, t.Window())
	if v == nil {
		return t.DefaultContextMenuAnchor()
	}
	var frame geom.Rect
	if leadRow, leadCol := t.leadCell(); leadRow == row && leadCol >= 0 {
		t.ScrollRowCellIntoView(row, leadCol)
		frame = v.CellFrame(row, leadCol)
	} else {
		t.ScrollRowIntoView(row)
		frame = v.RowFrame(row)
	}
	pt := geom.NewPoint(frame.X, frame.Bottom())
	if v != t {
		pt = v.AsPanel().PointTo(pt, t.AsPanel())
	}
	return pt
}

// axSelectOnly makes the row with the given id the whole of the selection, the anchor a later shift-click extends from,
// and the row the person is on, with the cell cursor in column col, or at row level for -1. A plain click does all
// three — setting the selection alone leaves the anchor wherever it last was, on a row that may not even be selected
// any more — and a person who has just moved the selection with an assistive technology and then shift-clicks expects
// the same thing to happen as if they had clicked the row themselves.
//
// The application is told the selection changed only when it did, exactly as DefaultMouseDown says nothing for a click
// on the row that is already the whole of the selection, and only once the person is on the row. An assistive
// technology re-selects the row it is already on constantly, and an application told its selection had changed does
// whatever it does when that happens. The selection is made either way, since it also puts the anchor and the person on
// the row.
func (t *Table[T]) axSelectOnly(id tid.TID, col int) {
	// The selection is not pruned first, since a prune that drops a row the table no longer shows reports that change
	// on its own, before the person is on the row; replacing a selection that still holds such a row is a change too.
	changed := len(t.selMap) != 1 || !t.selMap[id]
	// Nothing is left to prune either: the caller found the row in the row cache, so the one id the selection now holds
	// is known to be in it.
	t.selMap = map[tid.TID]bool{id: true}
	t.selNeedsPrune = false
	t.selAnchor = id
	t.setLead(id)
	t.setLeadColumn(col)
	t.MarkForRedraw()
	if changed {
		t.notifyOfSelectionChange()
	}
}

// axPerformInCell carries out a request aimed at a panel inside one of the table's cells. The cell is built and
// attached again, exactly as it is to hand it a mouse event, so that the panel the request is for exists and can reach
// its window; the panel is then found at the position within the cell it was described at. A widget that takes the
// keyboard focus while handling the request stays attached as the focused cell, as one that took it from a click would,
// at the index its row has once the panel that lost the focus has changed the rows, if it did; see uninstallCellForRow.
//
// A key naming a cell of something other than a table — a list keys its rows by index — is refused: the key travels
// with the request from whatever described the panel, and only the widget that put it there knows how to read it.
func (t *Table[T]) axPerformInCell(key axCellPanelKey, req accessibility.ActionRequest) bool {
	cellKey, ok := key.Cell.(accessibility.CellKey)
	if !ok {
		return false
	}
	row := t.axRowIndexForID(cellKey.Row)
	col := cellKey.Col
	if row < 0 || col < 0 || col >= len(t.Columns) {
		return false
	}
	// The cell is built in the view showing the row in this view's window (see anyWindow), where the request came from.
	if v := t.claimingViewIn(row, t.anyWindow(), false); v != t {
		return v != nil && v.axPerformInCell(key, req)
	}
	// The key that brought the request here named one of the table's virtual children. What it is being handed to is a
	// real panel, for which ActionRequest.Key is nil: an application's own action callback on a panel within a cell
	// would otherwise be given a key it never handed out, and a widget that keys virtual children of its own — a table
	// header nested in a cell — would take the table's key for one of its own and act at whatever position it matched.
	req.Key = nil
	cell := t.cell(row, col)
	t.installCell(cell, t.CellFrame(row, col))
	target := axPanelAtPath(cell, key.Path)
	if req.Action == accessibility.ShowContextMenu {
		if target == nil || !axMayShowContextMenu(target) || !t.axCellPanelMayShowContextMenu(target) {
			// Refused with nothing changed, as axShowCellPanelContextMenu would refuse it, before a press is ended.
			t.uninstallCell(cell, row, col)
			return false
		}
		if wnd := t.Window(); wnd != nil && wnd.inMouseDown {
			// A held button is released before the row is selected (see axShowRowContextMenu), and only once the
			// request is known not to be refused. The release may change the rows, so the row is looked up and the
			// cell built again afterwards.
			t.uninstallCell(cell, row, col)
			wnd.endPressesForContextMenu()
			if row = t.axRowIndexForID(cellKey.Row); row < 0 {
				return false
			}
			cell = t.cell(row, col)
			t.installCell(cell, t.CellFrame(row, col))
			if target = axPanelAtPath(cell, key.Path); target == nil {
				t.uninstallCell(cell, row, col)
				return false
			}
		}
		handled := t.axShowCellPanelContextMenu(cell, row, col, target, req)
		t.MarkForRedraw()
		return handled
	}
	handled := false
	if target != nil {
		handled = target.axDispatchAction(req, false)
	}
	t.uninstallCellForRow(cell, cellKey.Row, col)
	t.MarkForRedraw()
	return handled
}

// axCellPanelMayShowContextMenu implements axCellContextMenus: a panel in a cell offers its menu only when it or
// something within it can take the focus, which axShowCellPanelContextMenu needs to keep the cell attached.
func (t *Table[T]) axCellPanelMayShowContextMenu(p *Panel) bool {
	return p.Focusable() || p.FirstFocusableChild() != nil
}

// axShowCellPanelContextMenu carries out an assistive technology's request for the contextual menu of a panel in a
// cell: the panel, or its first focusable child, takes the focus unless the focus is already within the panel, so that
// the cell is adopted as the focused cell and stays attached while the menu is open, and the request is then handed to
// the panel, whose default handling opens the menu. The cell must be installed on entry, for the row at the given
// index; it is uninstalled here, which adopts it. Refused, with nothing changed, when axMayShowContextMenu refuses or
// nothing in the panel can take the focus, and refused when the panel is not within the focused cell afterwards, the
// row being gone or the focus not having stayed; see uninstallCellForRow. A text widget places its caret on the range
// the request names before the focus moves (see axContextMenuRangePlacer), and gives itself the focus doing so, so the
// row's id is taken first. Unlike a right-click, this opens the menu at once, so a wrapper the row builds afresh on
// every call is not refused; Panel.ShowContextMenu works out where the menu goes before drawing replaces it.
func (t *Table[T]) axShowCellPanelContextMenu(cell *Panel, row, col int, target *Panel,
	req accessibility.ActionRequest,
) bool {
	focus := target
	if !focus.Focusable() {
		focus = target.FirstFocusableChild()
	}
	if focus == nil || !axMayShowContextMenu(target) {
		t.uninstallCell(cell, row, col)
		return false
	}
	id := t.rowCache[row].row.ID()
	if placer, ok := target.Self.(axContextMenuRangePlacer); ok {
		placer.axPlaceMenuRange(req)
	}
	if wnd := t.Window(); wnd != nil && !panelContains(target, wnd.CurrentFocus()) {
		wnd.SetFocus(focus)
	}
	t.uninstallCellForRow(cell, id, col)
	if t.focusedCell == nil || !panelContains(t.focusedCell, target) {
		return false
	}
	return target.axDispatchAction(req, false)
}

// axActOnDisclosure carries out a request aimed at a row's disclosure triangle: pressing or toggling it turns the row
// the other way, and expanding or collapsing it turns the row that way.
func (t *Table[T]) axActOnDisclosure(key axDisclosureKey, req accessibility.ActionRequest) bool {
	row := t.axRowIndexForID(key.Row)
	if row < 0 {
		return false
	}
	switch req.Action {
	case accessibility.Press, accessibility.Toggle:
		return t.axSetRowOpen(row, !t.rowCache[row].row.IsOpen())
	case accessibility.Expand:
		return t.axSetRowOpen(row, true)
	case accessibility.Collapse:
		return t.axSetRowOpen(row, false)
	case accessibility.ScrollIntoView:
		t.ScrollRowIntoView(row)
		return true
	default:
		return false
	}
}

// axActOnCellContent passes a press or toggle aimed at a cell on to the content within the cell that can carry it out,
// with the cell built and attached as it is for a click. A screen reader moving through a table treats the cell as the
// unit and presses that, expecting the check box or button within it to respond.
//
// Each candidate is offered the request in turn until one of them reports having carried it out, because what a widget
// does with a request is only known from handing it over: a cell that holds a button and a check box advertises both a
// press and a toggle, since between them they offer both, yet only the check box has a state to move on, so a toggle
// handed to the button would be refused and the cell would have advertised something it then would not do.
//
// A candidate that was described as not offering the action is passed over rather than being handed it. The candidates
// are picked by the shape of the panel — one with an action callback or actor of its own, or one that handles both
// halves of a click — while what the cell advertises comes from what its content was actually described as offering,
// and the two part company for a widget that withdrew the action: a Field takes Press out of its own description, yet
// still looks pressable here because it handles both halves of a click. A press on a cell holding a field ahead of a
// button — advertised only because of the button — would otherwise be handed to the field, which does not act on a
// press but does not refuse one either, since the fallback synthesizes a click that merely drops the caret in it; the
// button would never see the press, and the field would be left as the table's focused cell, quietly starting an
// editing session nobody asked for.
// synthesizeClick says what becomes of a candidate that does not act on the request itself. An assistive technology
// pressing a cell gets the fallback a press anywhere else gets, a synthesized click, since a widget built out of
// nothing but mouse callbacks is pressed no other way. The space key at cell level does not: a cell holding a field
// looks pressable, because a field handles both halves of a click, and a space that merely dropped the caret in it
// would start an editing session nobody asked for in place of the table's own shortcut.
func (t *Table[T]) axActOnCellContent(row, col int, req accessibility.ActionRequest, synthesizeClick bool) bool {
	if col >= len(t.Columns) {
		return false
	}
	// What the cell was described as offering is known only to the view showing the row in this view's window (see
	// anyWindow), which described it.
	if v := t.claimingViewIn(row, t.anyWindow(), false); v != t {
		return v != nil && v.axActOnCellContent(row, col, req, synthesizeClick)
	}
	cellKey := accessibility.CellKey{Row: t.rowCache[row].row.ID(), Col: col}
	action := req.Action
	// The request named the cell, whose key is the table's own; the content it is being passed to is a real panel, for
	// which ActionRequest.Key is nil. See axPerformInCell.
	req.Key = nil
	cell := t.cell(row, col)
	t.installCell(cell, t.CellFrame(row, col))
	handled := false
	for _, target := range t.axCellTargetsOffering(cell, cellKey, action) {
		if target.axDispatchAction(req, !synthesizeClick) {
			handled = true
			break
		}
	}
	t.uninstallCell(cell, row, col)
	t.MarkForRedraw()
	return handled
}

// axCellTargetsOffering returns the panels within a cell that a press or a toggle may be handed to, in the order they
// should be tried: the ones whose description advertises the action first, then the ones that were not described at
// all. A panel that was described without the action is left out entirely, since the cell only advertises what its
// content was described as offering, and handing the request to something that was described as not offering it is how
// the cell comes to answer for a widget that never saw it.
//
// A panel with no description of its own is still tried, after the rest. The cell is built afresh for every request, so
// a row that builds something different from what it built when the window was last described has nothing to match
// against, and refusing everything then would be worse than the order the panels are in.
func (t *Table[T]) axCellTargetsOffering(cell *Panel, key accessibility.CellKey,
	action accessibility.Action,
) []*Panel {
	candidates := axPressableTargets(cell)
	offering := make([]*Panel, 0, len(candidates))
	undescribed := make([]*Panel, 0, len(candidates))
	for _, candidate := range candidates {
		path, ok := axPathFromRoot(cell, candidate)
		if !ok {
			undescribed = append(undescribed, candidate)
			continue
		}
		node := t.axDescribedCellNode(axCellPanelKey{Cell: key, Path: path})
		switch {
		case node == nil:
			undescribed = append(undescribed, candidate)
		case node.Actions.Has(action):
			offering = append(offering, candidate)
		}
	}
	return append(offering, undescribed...)
}

// axDescribedCellNode returns the node the table last described for the panel at a position within one of its cells, or
// nil if it did not describe one. The panels inside a cell exist only while the cell is built, so they are described
// under ids the table allocates for their position within it rather than under ids of their own; see axCellPanelKey.
func (t *Table[T]) axDescribedCellNode(key axCellPanelKey) *accessibility.Node {
	id := t.Accessibility.virtual[key].id
	if id == 0 {
		return nil
	}
	wnd := t.Window()
	if wnd == nil || wnd.ax == nil || wnd.ax.last == nil {
		return nil
	}
	return wnd.ax.last.Node(id)
}

// axPathFromRoot returns the position of p beneath root in the form axCellPanelKey.Path holds it: the child indexes on
// the way down from root, joined with dots. Reports false if p is not beneath root at all. This is the inverse of
// axPanelAtPath.
func axPathFromRoot(root, p *Panel) (string, bool) {
	var parts []string
	for one := p; one != root; one = one.parent {
		parent := one.parent
		if parent == nil {
			return "", false
		}
		index := slices.Index(parent.Children(), one)
		if index < 0 {
			return "", false
		}
		parts = append(parts, strconv.Itoa(index))
	}
	slices.Reverse(parts)
	return strings.Join(parts, "."), true
}

// axPressableTargets returns the panels at or beneath p, front to back, that might respond to a press or a toggle: ones
// with an accessibility action callback or actor of their own, and ones that handle both halves of a click.
//
// A hidden panel is left out along with everything beneath it, since nothing within something that is not drawn can be
// reached. A disabled panel is left out too, since every path refuses it — Window.mouseDown and Window.mouseUp pass
// over a panel that is not enabled, and so does axDispatchAction — but what is beneath it is not: being enabled is a
// panel's own property rather than something it passes down, and a click landing on an enabled widget nested inside a
// disabled wrapper is handed to that widget, so a request from an assistive technology must reach it too.
//
// What comes back is the panels that might respond, judged by their shape alone, which is not the same as the panels
// the cell was described as offering the action: a widget that withdrew the action from its own description still
// looks like one that would take it here. axCellTargetsOffering is what reconciles the two before anything is handed
// over.
func axPressableTargets(p *Panel) []*Panel {
	var targets []*Panel
	axAppendPressableTargets(&targets, p)
	return targets
}

// axAppendPressableTargets appends the panels at or beneath p that might respond to a press or a toggle to targets.
// The children come before the panel itself, and in index order, which is front to back: index 0 is drawn last and so
// sits on top, and a press must land where a click would rather than on whatever was drawn underneath.
func axAppendPressableTargets(targets *[]*Panel, p *Panel) {
	if p.Hidden {
		return
	}
	for _, child := range p.Children() {
		axAppendPressableTargets(targets, child)
	}
	if !p.Enabled() {
		return
	}
	if p.Accessibility.ActionCallback != nil || (p.MouseDownCallback != nil && p.MouseUpCallback != nil) {
		*targets = append(*targets, p)
	} else if _, ok := p.Self.(AccessibilityActor); ok {
		*targets = append(*targets, p)
	}
}

// axRowIndexForID returns the index of the row with the given id among the rows the table is currently showing, or -1
// if it is not showing one. A request from an assistive technology names a row by its id, since that is what the row
// was described under, and the rows may have been sorted or filtered since.
func (t *Table[T]) axRowIndexForID(id tid.TID) int {
	for i := range t.rowCache {
		if t.rowCache[i].row.ID() == id {
			return i
		}
	}
	return -1
}

// axSetRowOpen opens or closes a row on behalf of an assistive technology, bringing the table up to date with the
// change exactly as clicking the row's disclosure triangle would. Reports false if the row cannot have children at all,
// or if a filter is applied: a hierarchical filter shows every container it kept as open, whatever the container's own
// open state, and a flat one shows nothing beneath any row at all, so neither has anything to show for a change to an
// open state. The disclosure triangle a person would click is not there under either — drawn without a hit rect under a
// hierarchical filter, not drawn at all under a flat one — so an assistive technology let through would be told a row
// had opened or closed while everything it can observe stayed exactly as it was.
func (t *Table[T]) axSetRowOpen(row int, open bool) bool {
	if t.IsFiltered() {
		return false
	}
	data := t.rowCache[row].row
	if !data.CanHaveChildren() {
		return false
	}
	if data.IsOpen() == open {
		// The row is already the way it was asked to be, which is as good an outcome as having changed it.
		return true
	}
	data.SetOpen(open)
	t.SyncToModel()
	if !open {
		t.PruneSelectionOfUndisclosedNodes()
	}
	return true
}
