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
	"image"
	"slices"

	"github.com/richardwilkes/canvas/raster"
	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/uti"
	"github.com/richardwilkes/unison/accessibility"
	"github.com/richardwilkes/unison/drag"
	"github.com/richardwilkes/unison/enums/mod"
)

// headlessWindow is the stand-in for an operating system window. There are no decorations, so the frame rect and the
// content rect are the same rectangle, expressed in the screen's logical coordinate space.
type headlessWindow struct {
	hs            *headlessState
	w             *Window
	pixels        *raster.Pixmap // the frame last presented, nil until the first draw
	frame         *image.RGBA    // pixels converted for a capture, nil until one asks and again after each draw
	cursor        *Cursor
	axTree        *accessibility.Tree
	title         string
	icons         []*image.NRGBA
	dragTypes     []*uti.DataType
	axEvents      []accessibility.Event
	rect          geom.Rect
	restoreRect   geom.Rect
	visible       bool
	destroyed     bool
	frameDark     bool
	frameThemeSet bool
}

// headlessWindowFor returns the headless backing of w, or nil if w has none (it belongs to the OS or was hand-built by
// a test). The backing stays attached after the window has been destroyed, so that every api* call made on a dead
// window during a headless session still lands here rather than falling through to the OS backend.
func headlessWindowFor(w *Window) *headlessWindow {
	if w == nil || w.wnd == nil {
		return nil
	}
	return w.wnd.hw
}

// newWindow creates the headless backing for w. The initial rect is one point square rather than empty, matching what
// cocoa.NewWindow starts a real window at, so the first prepareCanvas is never asked for a zero-sized surface. The
// window does not join the z-order stack until it is shown.
func (s *headlessState) newWindow(w *Window) *headlessWindow {
	hw := &headlessWindow{
		hs:   s,
		w:    w,
		rect: geom.NewRect(0, 0, 1, 1),
	}
	hw.updateFrameTheme()
	return hw
}

// destroy detaches the window from the session. It must tolerate being called more than once: finishQuit destroys
// every window directly rather than through Dispose(), and a modal window that was closed that way is destroyed a
// second time by the Dispose() that RunModal defers. The OS backends never see that sequence, since the native
// quitting() exits the process before finishQuit runs.
func (hw *headlessWindow) destroy() {
	if hw.destroyed {
		return
	}
	hw.destroyed = true
	w := hw.w
	// A destroyed window is invalid and off the screen whether or not it came here through Dispose(), which is the
	// only path that marks a window invalid on its own. The finishQuit path does not, and a window it tore down that
	// still reported itself valid would go on being drawn and go on being composited into a capture.
	w.valid = false
	hw.visible = false
	if w.root != nil {
		// Bump the tooltip sequence so a tooltip timer that is already armed does nothing when it fires.
		w.ClearTooltip()
	}
	hs := hw.hs
	hs.stack = slices.DeleteFunc(hs.stack, func(other *Window) bool { return other == w })
	// The grab and the hover go the way they do in hide(), with one difference: no exit is delivered to this window,
	// since it is no longer valid and has no root panel left to route one through. The window revealed underneath it is
	// still entered, so hover state read between the dispose and the next pointer event is right rather than merely
	// self-correcting.
	hw.releasePointer(false)
	if hs.focused == w {
		// Hand the focus back to the frontmost window that can hold it, as hide() does and as the platforms do when the
		// key window closes. This cannot be left to Window.Dispose(), which refocuses firstVisibleTopLevelWindow() only
		// when the window was the ActiveWindow(): a transient window never is, so disposing of one that had taken the
		// focus with ToFront() would otherwise leave nothing focused and every key event dropped until the next click.
		// The two do not fight over it: the window chosen here is at the front of the window list by the time Dispose()
		// looks, so its ToFront() finds the focus already where it would have put it. The focus is cleared before the
		// handoff rather than resigned by it, since the window is mid-destruction and, on the Dispose() path, has
		// already had its content torn out — which means lostFocus() never runs for it, so the flag it would have
		// cleared is cleared here, or the disposed window would go on reporting Focused() true forever. The native
		// backends get their resign notification while the delegate is still attached, so lostFocus() runs there.
		hs.focused = nil
		w.focused = false
		hs.setFocus(hs.topVisibleNonTransient())
	}
	// Last, so that a drag ending here finds the window already out of the z-order and hands the pointer to whatever
	// is now underneath it.
	hs.dragWindowDestroyed(w)
}

// releasePointer takes the window out of the input router's pointer state, for a window that is leaving the screen:
// the grab a press in it installed is released along with the buttons that press was holding, and if the pointer was
// in it, it is exited — when exit is true and the window is still valid — and whatever the pointer is now over is
// entered instead. hide(), minimize() and destroy() all need this, since a window that is hidden, minimized or gone is
// skipped by the same routing checks and would otherwise go on receiving every motion and hold the buttons down for
// the rest of the session.
func (hw *headlessWindow) releasePointer(exit bool) {
	hs := hw.hs
	if hs.capture == hw.w {
		// A press cannot be completed in a window that is no longer on the screen, so the grab it installed goes with
		// it and the buttons it was holding are forgotten — the same reasoning finishDrag applies to the press a drag
		// consumed. Leaving the grab in place would go on handing every motion to a window that is not there to
		// receive it, and leaving the buttons behind would have them recorded as down until some release happened to
		// arrive, which nothing guarantees: the window may well be disposed of before one ever does. buttonReleased
		// does its own bookkeeping only for a window that holds the pointer, and every external drag would be refused
		// on the strength of a press that no longer exists.
		hs.capture = nil
		clear(hs.buttons)
	}
	if hs.hover == hw.w {
		// A window server generates a crossing when a window unmaps or iconifies — an X11 LeaveNotify — so the window
		// is told the pointer has left it, since the panels within it still believe it is in them. updateHover only
		// exits the window it finds in hover, so that exit is delivered here, before hover is cleared, and updateHover
		// then enters whatever the pointer has been left over.
		if exit && hw.w.IsValid() {
			hw.w.pointerLeft()
		}
		hs.hover = nil
		if hs.drag == nil {
			// While a drag is in flight the pointer belongs to it rather than to the hover, and finishDrag performs the
			// entry when the drag hands the pointer back.
			hs.updateHover(hs.pointer, hs.lastMods)
		}
	}
}

func (hw *headlessWindow) setTitle(title string) {
	hw.title = title
}

func (hw *headlessWindow) setTitleIcons(images []*image.NRGBA) {
	hw.icons = images
}

// display returns the display the window is on, as BestDisplayForRect has it, or the primary one when it is on none.
func (hw *headlessWindow) display() *Display {
	if d := bestDisplayAmong(hw.hs.allDisplays(), hw.rect); d != nil {
		return d
	}
	return hw.hs.display
}

func (hw *headlessWindow) frameRect() geom.Rect {
	return hw.rect
}

func (hw *headlessWindow) contentRect() geom.Rect {
	return hw.rect
}

func (hw *headlessWindow) pointToScreen(pt geom.Point) geom.Point {
	return hw.rect.Point.Add(pt)
}

func (hw *headlessWindow) pointFromScreen(pt geom.Point) geom.Point {
	return pt.Sub(hw.rect.Point)
}

// menuStackChanged records whether the window's menu stack is open, so that a press outside it closes it (see
// closeMenuStackOutside), as the platforms' event monitors and pointer grabs do. A stack opened for another window
// takes over, and only the window it serves clears it.
func (hw *headlessWindow) menuStackChanged(open bool) {
	hs := hw.hs
	switch {
	case open:
		hs.menuStackOwner = hw.w
	case hs.menuStackOwner == hw.w:
		hs.menuStackOwner = nil
	}
}

// suggestionsChanged records whether the window's field suggestions are showing, so that a press outside the window
// hides them (see closeMenuStackOutside), as the platforms' event monitors and pointer grabs do for an open menu stack.
func (hw *headlessWindow) suggestionsChanged(showing bool) {
	hs := hw.hs
	switch {
	case showing:
		hs.suggestionsOwner = hw.w
	case hs.suggestionsOwner == hw.w:
		hs.suggestionsOwner = nil
	}
}

// closeMenuStackOutside closes the open menu stack for a press on target, or on no window when target is nil, unless
// target is the stack's owner or one of its popup menu windows, whose root panels handle the press themselves, and
// hides the field suggestions showing for any window but target's top-level window the same way. The press is
// delivered afterwards, as it is on macOS.
func (s *headlessState) closeMenuStackOutside(target *Window) {
	if owner := s.menuStackOwner; owner != nil && target.menuOwner() != owner && owner.root != nil {
		owner.root.closeMenuStackStoppingAt(nil)
	}
	if owner := s.suggestionsOwner; owner != nil && target.menuOwner() != owner {
		owner.hideSuggestions()
	}
}

// frameRectForContentRect is the identity, since a headless window has no decorations around its content.
func (hw *headlessWindow) frameRectForContentRect(contentRect geom.Rect) geom.Rect {
	return contentRect
}

// contentRectForFrameRect is the identity, since a headless window has no decorations around its content.
func (hw *headlessWindow) contentRectForFrameRect(frameRect geom.Rect) geom.Rect {
	return frameRect
}

func (hw *headlessWindow) ensureOnDisplay() {
	revised := hw.display().FitRectOnto(hw.rect)
	if revised != hw.rect {
		// Go back through the window rather than assigning the rect directly, so the size is still run past the
		// window's minimum and maximum and the resize and move callbacks fire. This mirrors nativeEnsureOnDisplay.
		hw.w.SetFrameRect(revised)
	}
}

func (hw *headlessWindow) setContentRect(rect geom.Rect) {
	previous := hw.rect
	hw.rect = rect
	hw.w.MarkForRedraw()
	// Report the change synchronously, the way AppKit does when a window's frame is set. X11 is asynchronous, so on
	// that platform these callbacks instead arrive later, when the ConfigureNotify comes back.
	if previous.Size != rect.Size {
		hw.w.resized()
	}
	if previous.Point != rect.Point {
		hw.w.moved()
	}
}

func (hw *headlessWindow) currentKeyModifiers() mod.Modifiers {
	return hw.hs.lastMods
}

// updateFrameTheme records the frame theme the window was asked to take. There is no OS-drawn frame to apply it to, so
// what a test can observe, through HeadlessScreen.FrameDark, is whether the request reached the window and what it
// asked for. It is recorded for an undecorated window too, since it is the request that is under test.
func (hw *headlessWindow) updateFrameTheme() {
	hw.frameDark = IsDarkModeEnabled()
	hw.frameThemeSet = true
}

// updateCursorImage records the cursor the window resolved to. There is nothing to draw it with, so what a test can
// observe is which cursor was chosen, both per window and for the screen as a whole.
func (hw *headlessWindow) updateCursorImage() {
	hw.cursor = hw.w.cursor
	hw.hs.cursor = hw.w.cursor
}

func (hw *headlessWindow) cursorInContentArea() bool {
	return hw.hs.pointer.In(hw.rect)
}

// cursorPosition returns the pointer position in the window's own coordinate space, which, as on the real platforms,
// is still reported when the pointer is outside the window.
func (hw *headlessWindow) cursorPosition() geom.Point {
	return hw.hs.pointer.Sub(hw.rect.Point)
}

func (hw *headlessWindow) backingScale() geom.Point {
	return geom.NewPoint(hw.hs.cfg.Scale, hw.hs.cfg.Scale)
}

// textSettings are the session's, the same for every window.
func (hw *headlessWindow) textSettings() (geometry PixelGeometry, gamma, contrast float32, final bool) {
	gamma, contrast = hw.hs.textGamma()
	return hw.hs.textPixelGeometry(), gamma, contrast, true
}

func (hw *headlessWindow) minimize() {
	if hw.w.minimized {
		hw.restore()
		return
	}
	hw.w.minimized = true
	if hw.w.MinimizedCallback != nil {
		SafeCall(func() { hw.w.MinimizedCallback(true) })
	}
	// A minimized window is skipped by input routing and by Capture(), exactly as a hidden one is, so it can hold
	// neither the pointer nor the focus: the grab and the hover go the way they do in hide(), with the window exited
	// as a window server's LeaveNotify on iconify would have it, and the focus is handed on.
	hw.releasePointer(true)
	if hw.hs.focused == hw.w {
		hw.hs.setFocus(hw.hs.topVisibleNonTransient())
	}
}

// restore takes a minimized window back out of that state and, if it is on the screen, activates it. Activation is
// what both platforms do on restoration: X11 deiconifies the window and the window manager then focuses it as it maps,
// and AppKit's deminiaturize makes it the key window again. That is the same pair of steps acquireFocusAndBringToFront
// takes, minus the show(): the window never stopped being visible, it was merely being skipped for as long as it was
// minimized. A window that was hidden while minimized is left alone, since restoring it does not put it back on the
// screen.
func (hw *headlessWindow) restore() {
	hw.w.minimized = false
	if hw.w.MinimizedCallback != nil {
		SafeCall(func() { hw.w.MinimizedCallback(false) })
	}
	if hw.visible {
		hw.hs.raise(hw.w)
		// Back on the screen, so it is painted again, exactly as show() does for a window that was hidden. The redraw
		// the event loop kept pending while the window was minimized would have it drawn on the next pass anyway, but
		// nothing has posted a wake-up for that pass, and a window that has just been restored must not have to wait
		// for an unrelated event to be painted — and, when an assistive technology is being served, described afresh
		// after having been withdrawn.
		hw.w.MarkForRedraw()
		hw.hs.setFocus(hw.w)
	}
}

func (hw *headlessWindow) maximize() {
	maximized := !hw.w.maximized
	hw.w.maximized = maximized
	if hw.w.MaximizedCallback != nil {
		SafeCall(func() { hw.w.MaximizedCallback(maximized) })
	}
	target := hw.restoreRect
	if maximized {
		hw.restoreRect = hw.rect
		target = hw.display().Usable
	}
	// Route through the window so the resize and move callbacks fire, exactly as they do when a window manager
	// maximizes a real window.
	hw.w.SetContentRect(target)
}

// isVisible reports whether the window is on the screen, which a minimized window is not. That is what both platforms
// that can be asked answer: X11 unmaps an iconified window, so IsWindowVisible is false for it, and AppKit's isVisible
// is NO for a miniaturized one. It matters beyond hit-testing and capture, which consult hw.visible and w.minimized
// themselves: the event loop draws the windows that report themselves visible and withdraws from an assistive
// technology the ones that do not, so a minimized window answering true here would go on being drawn and described as
// though a person could see it.
//
// Asked through the window rather than reading the flag, so that a backing with no window attached — which is what a
// test that checks the dispatch alone builds — answers rather than crashes.
func (hw *headlessWindow) isVisible() bool {
	return hw.visible && !hw.w.IsMinimized()
}

func (hw *headlessWindow) show() {
	if hw.visible {
		return
	}
	hw.visible = true
	hw.hs.raise(hw.w)
	hw.w.MarkForRedraw()
	// Deliberately no focus change: this is the equivalent of orderFront on macOS and MapWindow on X11. ToFront()
	// layers acquireFocusAndBringToFront on top of it when the window should also take the focus.
}

func (hw *headlessWindow) hide() {
	if !hw.visible {
		return
	}
	hw.visible = false
	hs := hw.hs
	hs.stack = slices.DeleteFunc(hs.stack, func(other *Window) bool { return other == hw.w })
	hw.releasePointer(true)
	if hs.focused == hw.w {
		hs.setFocus(hs.topVisibleNonTransient())
	}
}

// acquireFocusAndBringToFront is the other half of ToFront(): the window is shown if it was not already, restored if
// it was minimized, raised to the top of the z-order, and given the keyboard focus. show() is used rather than setting
// the flag, so that a window reaching this without having been shown still joins the z-order and gets its first draw.
// The restoration is what AppKit's makeKeyAndOrderFront: does to a miniaturized window, and it is needed because a
// minimized window is still visible: show() would leave it minimized, and raising and focusing it in that state would
// make a focused window that receives every key event yet is skipped by hit-testing, by Capture() and by WindowAt().
// This is reached without anything exotic, since Window.Dispose() calls ToFront() on the first visible or minimized
// top-level window in the window list and RunModal's defer calls it on the window that was active.
func (hw *headlessWindow) acquireFocusAndBringToFront() {
	hw.show()
	if hw.w.minimized {
		hw.restore()
	}
	hw.hs.raise(hw.w)
	hw.hs.setFocus(hw.w)
}

// cancelMouseCapture releases the grab a press in this window installed, along with the buttons that press was
// holding, and then puts the pointer back over whatever it is actually above: the tail of buttonReleased, without the
// delivery. The window stays on the screen, so unlike releasePointer there is no exit to deliver for it.
func (hw *headlessWindow) cancelMouseCapture() {
	hs := hw.hs
	if hs.capture != hw.w {
		return
	}
	hs.capture = nil
	clear(hs.buttons)
	hs.updateHover(hs.pointer, hs.lastMods)
}

func (hw *headlessWindow) updateRegisteredDragTypes(types []*uti.DataType) {
	hw.dragTypes = types
}

// startDrag runs the source side of a drag & drop as a nested event loop, which is what the Linux and Windows backends
// do: the drag owns the thread until it ends, and the cleanup the source registered runs when it returns. The events
// the drag is made of — the motions that carry it and the release that drops it — are the ones already queued behind
// the press that led here, and this loop consumes them exactly as the outer one would have.
func (hw *headlessWindow) startDrag(img *Image, origin geom.Point, opMask drag.Op, data ...drag.Data) {
	defer hw.w.dragSourceFinished()
	hs := hw.hs
	if hs.drag != nil {
		// Nothing can start a second drag: the pointer is already spoken for, here by a drag from outside the
		// application, since Window.StartDrag refuses on its own while one of this application's is in progress. The
		// platforms cannot even be asked, so there is no established behavior to copy — record it for Errors() and
		// leave the drag in progress alone. The deferred dragSourceFinished then winds up the drag that never began.
		hw.startDragRefused()
		return
	}
	hs.beginDrag(hw.w, img, origin, opMask, data)
	for hs.drag != nil && !hs.terminated.Load() {
		processEvents()
	}
}

// startDragRefused records, for Errors(), a StartDrag made while a drag & drop was already in progress. It is reached
// from Window.StartDrag for a drag this application is still holding and from startDrag for one from outside it, so
// that both refusals read the same to a test.
func (hw *headlessWindow) startDragRefused() {
	hw.hs.recordError(errs.New("a drag & drop session is already in progress"))
}

// presentCPUPixels adopts the freshly rendered frame as what is now "on the screen" for this window.
func (hw *headlessWindow) presentCPUPixels(pixels *raster.Pixmap) {
	if hw.pixels == nil || hw.pixels.Width != pixels.Width || hw.pixels.Height != pixels.Height {
		hw.pixels = raster.NewPixmap(pixels.Width, pixels.Height)
	}
	// The copy matters: the next draw renders into pixels, and a capture made while it does must still get this
	// frame. Most frames are never captured, so the words are copied as they are, into a buffer that is reused, and
	// presentedFrame converts them only when a capture asks.
	width := int(pixels.Width)
	stride := int(pixels.RowPixels)
	for y := range int(pixels.Height) {
		copy(hw.pixels.Pix[y*width:(y+1)*width], pixels.Pix[y*stride:])
	}
	hw.frame = nil
}

// presentedFrame returns the frame the window last presented, or nil if it has never drawn. The image is shared by
// every caller until the next frame is presented, so it must not be modified.
func (hw *headlessWindow) presentedFrame() *image.RGBA {
	if hw.frame == nil && hw.pixels != nil {
		// RGBA8888Bytes hands back a newly allocated copy in memory byte order (R, G, B, A per pixel) with the color
		// channels already multiplied by alpha, which is exactly image.RGBA's layout, so the bytes are adopted as they
		// are.
		hw.frame = &image.RGBA{
			Pix:    hw.pixels.RGBA8888Bytes(),
			Stride: 4 * int(hw.pixels.Width),
			Rect:   image.Rect(0, 0, int(hw.pixels.Width), int(hw.pixels.Height)),
		}
	}
	return hw.frame
}

// The z-order stack runs back to front: the last entry is the topmost window. Only windows that are currently visible
// are in it. All of the following are UI thread only.

// raise moves w to the top of its tier of the z-order, below every window of a higher tier. The tiers match the
// window levels the platforms give them: popup windows above floating ones, and floating ones above the rest. See
// windowStackLevel.
func (s *headlessState) raise(w *Window) {
	s.stack = slices.DeleteFunc(s.stack, func(other *Window) bool { return other == w })
	level := windowStackLevel(w)
	i := len(s.stack)
	for i > 0 && windowStackLevel(s.stack[i-1]) > level {
		i--
	}
	s.stack = slices.Insert(s.stack, i, w)
}

// windowStackLevel returns the z-order tier of w: 2 for a popup window, a menu's, a tooltip's or a field's
// suggestions', 1 for a floating window and 0 for any other, including an application's own window of one of those
// kinds.
func windowStackLevel(w *Window) int {
	switch {
	case w.isPopup():
		return 2
	case w.floating:
		return 1
	default:
		return 0
	}
}

// windowAt returns the topmost window containing pt, or nil if there is none. pt is in the screen's logical
// coordinate space. A tooltip window is passed over, as the platforms pass mouse input through it to what is beneath; a
// field's suggestions window is not, since it takes clicks as a menu's does.
func (s *headlessState) windowAt(pt geom.Point) *Window {
	for i := len(s.stack) - 1; i >= 0; i-- {
		w := s.stack[i]
		if w.isTooltipWindow() {
			continue
		}
		if hw := headlessWindowFor(w); hw != nil && hw.visible && !w.minimized && pt.In(hw.rect) {
			return w
		}
	}
	return nil
}

// topVisibleNonTransient returns the frontmost window that can hold the focus, or nil if there is none. Transient
// windows (menus, tooltips) are never considered active, so they are skipped.
func (s *headlessState) topVisibleNonTransient() *Window {
	for _, w := range slices.Backward(s.stack) {
		if hw := headlessWindowFor(w); hw != nil && hw.visible && !w.minimized && !w.transient {
			return w
		}
	}
	return nil
}

// setFocus moves the keyboard focus to next, which may be nil.
func (s *headlessState) setFocus(next *Window) {
	if s.focused == next {
		return
	}
	previous := s.focused
	s.focused = next
	// Resign before become, the order AppKit uses, so the outgoing window has finished giving up the focus — which
	// includes synthesizing a mouse up for any button still held — before the incoming one starts claiming it.
	if previous != nil && previous.IsValid() {
		previous.lostFocus()
	}
	if next != nil {
		// gainedFocus reorders windowList and refuses the focus itself when the window is blocked by a modal, so
		// there is nothing further to decide here.
		next.gainedFocus()
	}
}
