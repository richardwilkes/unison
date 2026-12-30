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
	"image"
	"sync/atomic"
	"time"

	"github.com/richardwilkes/canvas/raster"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/uti"
	"github.com/richardwilkes/toolbox/v3/xos"
	"github.com/richardwilkes/unison/accessibility"
	"github.com/richardwilkes/unison/drag"
	"github.com/richardwilkes/unison/enums/mod"
)

// Everything the platform-neutral part of this package needs from the operating system — starting and stopping the
// application, pumping events, creating and manipulating windows, displays, cursors, the clipboard, menus and file
// dialogs — is expressed as an api* function or method. This file is the complete list of them and is the only place
// that decides where each one goes. There are two possible destinations:
//
//   - The OS implementation, named native* and written once per GOOS in the _darwin.go, _linux.go and _windows.go
//     files. Those are selected by file name suffix; the few files shared by more than one GOOS (console_other.go,
//     menu_bar_other.go and menu_factory_other.go) carry a //go:build constraint instead. There is no cgo anywhere.
//   - An in-memory headless backend, used for testing user interfaces with no display attached. It stands in for the
//     screen, the window server and the OS event queue, so a test can run the real event loop, inject input and read
//     back rendered pixels on a machine that has no windowing system at all.
//
// Confining the choice to these wrappers keeps both sides simple: the platform-neutral code above never learns that a
// headless backend exists, and the OS code below never learns that it can be bypassed. Each wrapper is therefore a
// one-liner, dispatching on whether a headless session is currently active — or passing straight through, for the
// few things that are about the process rather than the screen and so have no headless side at all.
//
// The native code also has native* helpers of its own that it calls among itself, such as nativePollEvents, which the
// platform-neutral code never reaches and which therefore have no wrapper here. TestAPIWrappersLiveInPlatformAPI keeps
// the list in this file complete by checking that no api* function is declared anywhere else.
//
// Per-window platform state is reached the same way. Window.wnd is an *apiWindow and Window.glCtx is an *apiGLContext,
// each of which embeds the OS struct, so the native code's field access (w.wnd.view, w.wnd.id, w.glCtx.ctx, ...) is
// promoted through the embedding and compiles unchanged.

// apiWindow is the per-window platform state held in Window.wnd.
type apiWindow struct {
	// hw is non-nil only for windows created while a headless session was active and is what every Window.api* method
	// dispatches on. A nil hw therefore means "this window belongs to the OS", which is also what hand-built windows
	// such as the &Window{wnd: &apiWindow{}} used by tests get, leaving them on the native path exactly as before.
	hw *headlessWindow
	nativeWindow
}

// apiGLContext is the per-window OpenGL context state held in Window.glCtx.
type apiGLContext struct {
	nativeGLContext
	// headless is true for a context belonging to a window created while a headless session was active and is what
	// every apiGLContext method dispatches on, so a context keeps its backend for life just as its window does.
	headless bool
}

// headlessActive holds the headless session that is currently standing in for the operating system, or nil when the
// real one is in use. It is atomic because apiPostEmptyEvent is reached from arbitrary goroutines (InvokeTask and the
// timers behind InvokeTaskAfter), while the session is published and retired by the UI thread.
var headlessActive atomic.Pointer[headlessState]

// activeHeadless returns the active headless session, or nil if the application is talking to the real operating
// system. It is safe to call from any goroutine.
func activeHeadless() *headlessState {
	return headlessActive.Load()
}

// Application startup, shutdown and the event loop.

func apiBeginStartup() error {
	if hs := activeHeadless(); hs != nil {
		return hs.beginStartup()
	}
	return nativeBeginStartup()
}

func apiFilesRequestedAtLaunch() []string {
	if activeHeadless() != nil {
		return nil
	}
	return nativeFilesRequestedAtLaunch()
}

func apiLateInit() {
	if hs := activeHeadless(); hs != nil {
		hs.lateInit()
		return
	}
	nativeLateInit()
}

func apiFinalFinishStartup() {
	if hs := activeHeadless(); hs != nil {
		hs.finalFinishStartup()
		return
	}
	nativeFinalFinishStartup()
}

func apiTerminate() error {
	if hs := activeHeadless(); hs != nil {
		return hs.terminate()
	}
	return nativeTerminate()
}

func apiBeep() {
	if hs := activeHeadless(); hs != nil {
		hs.beep()
		return
	}
	nativeBeep()
}

func apiIsColorModeTrackingPossible() bool {
	if hs := activeHeadless(); hs != nil {
		return hs.isColorModeTrackingPossible()
	}
	return nativeIsColorModeTrackingPossible()
}

func apiIsDarkModeEnabled() bool {
	if hs := activeHeadless(); hs != nil {
		return hs.isDarkModeEnabled()
	}
	return nativeIsDarkModeEnabled()
}

// apiTextPixelGeometry is the subpixel layout of the primary display, or of the whole desktop where the platform has
// only the one. A window asks for that of the display it is on through apiTextSettings.
func apiTextPixelGeometry() (geometry PixelGeometry, final bool) {
	if hs := activeHeadless(); hs != nil {
		return hs.textPixelGeometry(), true
	}
	return nativeTextPixelGeometry()
}

// apiDefaultTextGamma is the platform's gamma and contrast for the primary display, or for the whole desktop where the
// platform has only the one. A window asks for those of the display it is on through apiTextSettings.
func apiDefaultTextGamma() (gamma, contrast float32) {
	if hs := activeHeadless(); hs != nil {
		return hs.textGamma()
	}
	return nativeDefaultTextGamma()
}

// apiTextFitting is how the platform fits the glyphs of its own text to the pixel grid.
func apiTextFitting() *textFitting {
	if hs := activeHeadless(); hs != nil {
		return hs.textFitting()
	}
	return nativeTextFitting()
}

func apiDoubleClickInterval() time.Duration {
	if hs := activeHeadless(); hs != nil {
		return hs.doubleClickInterval()
	}
	return nativeDoubleClickInterval()
}

func apiWaitEvents() {
	if hs := activeHeadless(); hs != nil {
		hs.waitEvents()
		return
	}
	nativeWaitEvents()
}

func apiPostEmptyEvent() {
	if hs := activeHeadless(); hs != nil {
		hs.postEmptyEvent()
		return
	}
	nativePostEmptyEvent()
}

func apiWithAutoreleasePool(f func()) {
	if hs := activeHeadless(); hs != nil {
		hs.withAutoreleasePool(f)
		return
	}
	nativeWithAutoreleasePool(f)
}

// apiAttachConsole is a pass-through: attaching the process to its parent's console is about where the process's
// standard streams go, not about the screen, and a headless session has no reason to want it done any differently.
func apiAttachConsole() {
	nativeAttachConsole()
}

// Displays.

func apiPrimaryDisplay() *Display {
	if hs := activeHeadless(); hs != nil {
		return hs.primaryDisplay()
	}
	return nativePrimaryDisplay()
}

func apiAllDisplays() []*Display {
	if hs := activeHeadless(); hs != nil {
		return hs.allDisplays()
	}
	return nativeAllDisplays()
}

// apiUsableInWindowUnits returns the usable area of the display in the coordinate space used by window rects. Which
// space that is varies by platform, so the conversion belongs to the platform implementation. A headless session
// places windows in the display's own coordinate space, so there is nothing to convert. It dispatches on the display's
// own flag rather than on the currently active session, as the window and cursor methods do, so a display built by
// the OS before a session and read during one is still converted the way its backend requires.
func (d *Display) apiUsableInWindowUnits() geom.Rect {
	if d.headless {
		return d.Usable
	}
	return d.nativeUsableInWindowUnits()
}

// apiRectToWindowUnits converts a rect from the display's own coordinate space into the space window rects use, the
// conversion apiUsableInWindowUnits applies to the usable area, and apiRectFromWindowUnits is its inverse. Math that
// compares or clamps rects has to happen in the display's space: on Windows the window-rect space keeps a raw-pixel
// origin with a logical size, so a window rect's far edges cannot be computed in it at any display scale but 1.
func (d *Display) apiRectToWindowUnits(r geom.Rect) geom.Rect {
	if d.headless {
		return r
	}
	return d.nativeRectToWindowUnits(r)
}

// apiRectFromWindowUnits is the inverse of apiRectToWindowUnits.
func (d *Display) apiRectFromWindowUnits(r geom.Rect) geom.Rect {
	if d.headless {
		return r
	}
	return d.nativeRectFromWindowUnits(r)
}

// Cursors.

func apiNewCursor(src *cursorSource) *Cursor {
	if hs := activeHeadless(); hs != nil {
		return hs.newCursor(src)
	}
	return nativeNewCursor(src)
}

// apiDestroy dispatches on the cursor's own headless flag rather than on the currently active session, so a cursor
// keeps the backend it was created with for its whole life. A native cursor created before a session and destroyed
// during one — by syncBuiltInCursors on a theme change, or by finishQuit's loop over cursorList — would otherwise have
// its OS resource leaked.
func (c *Cursor) apiDestroy() {
	if c.headless {
		// Headless cursors are inert: there is no OS resource behind them to release.
		return
	}
	c.nativeDestroy()
}

// Clipboard.

func apiClipboardAvailableDataTypes() []string {
	if hs := activeHeadless(); hs != nil {
		return hs.clipboardAvailableDataTypes()
	}
	return nativeClipboardAvailableDataTypes()
}

func apiClipboardHasDataType(dataType *uti.DataType) bool {
	if hs := activeHeadless(); hs != nil {
		return hs.clipboardHasDataType(dataType)
	}
	return nativeClipboardHasDataType(dataType)
}

func apiClipboardGetData(dataType *uti.DataType) []byte {
	if hs := activeHeadless(); hs != nil {
		return hs.clipboardGetData(dataType)
	}
	return nativeClipboardGetData(dataType)
}

func apiClipboardSetData(data ...drag.Data) {
	if hs := activeHeadless(); hs != nil {
		hs.clipboardSetData(data...)
		return
	}
	nativeClipboardSetData(data...)
}

// Browser.

func apiOpenBrowser(url string) error {
	if hs := activeHeadless(); hs != nil {
		hs.openBrowser(url)
		return nil
	}
	return xos.OpenBrowser(url)
}

// Menus.

func apiNewDefaultMenuFactory() MenuFactory {
	if hs := activeHeadless(); hs != nil {
		return hs.newDefaultMenuFactory()
	}
	return nativeNewDefaultMenuFactory()
}

func apiQuitMenuTitle() string {
	if hs := activeHeadless(); hs != nil {
		return hs.quitMenuTitle()
	}
	return nativeQuitMenuTitle()
}

func apiAddAppMenuEntries(m Menu) {
	if hs := activeHeadless(); hs != nil {
		hs.addAppMenuEntries(m)
		return
	}
	nativeAddAppMenuEntries(m)
}

// File dialogs.

func apiNewOpenDialog() OpenDialog {
	if hs := activeHeadless(); hs != nil {
		return hs.newOpenDialog()
	}
	return nativeNewOpenDialog()
}

func apiNewSaveDialog() SaveDialog {
	if hs := activeHeadless(); hs != nil {
		return hs.newSaveDialog()
	}
	return nativeNewSaveDialog()
}

// Windows. Every one of these dispatches on the window's own hw field rather than on the currently active session, so
// a window keeps the backend it was created with for its whole life.

// apiInit is where a window picks its side: a window created while a headless session is active gets the headless
// backend, and one created at any other time gets the OS.
func (w *Window) apiInit() error {
	if hs := activeHeadless(); hs != nil {
		w.wnd.hw = hs.newWindow(w)
		if w.glCtx != nil {
			// A headless session forces CPU rendering, so nothing will ever ask this context for anything, but mark it
			// all the same: a context, like its window, answers for itself rather than asking what is active now.
			w.glCtx.headless = true
		}
		return nil
	}
	return w.nativeInit()
}

func (w *Window) apiDestroy() {
	if hw := w.wnd.hw; hw != nil {
		hw.destroy()
		return
	}
	w.nativeDestroy()
}

func (w *Window) apiSetTitle(title string) {
	if hw := w.wnd.hw; hw != nil {
		hw.setTitle(title)
		return
	}
	w.nativeSetTitle(title)
}

func (w *Window) apiSetTitleIcons(images []*image.NRGBA) {
	if hw := w.wnd.hw; hw != nil {
		hw.setTitleIcons(images)
		return
	}
	w.nativeSetTitleIcons(images)
}

func (w *Window) apiDisplay() *Display {
	if hw := w.wnd.hw; hw != nil {
		return hw.display()
	}
	return w.nativeDisplay()
}

func (w *Window) apiFrameRect() geom.Rect {
	if hw := w.wnd.hw; hw != nil {
		return hw.frameRect()
	}
	return w.nativeFrameRect()
}

func (w *Window) apiFrameRectForContentRect(contentRect geom.Rect) geom.Rect {
	if hw := w.wnd.hw; hw != nil {
		return hw.frameRectForContentRect(contentRect)
	}
	return w.nativeFrameRectForContentRect(contentRect)
}

func (w *Window) apiEnsureOnDisplay() {
	if hw := w.wnd.hw; hw != nil {
		hw.ensureOnDisplay()
		return
	}
	w.nativeEnsureOnDisplay()
}

func (w *Window) apiContentRect() geom.Rect {
	if hw := w.wnd.hw; hw != nil {
		return hw.contentRect()
	}
	return w.nativeContentRect()
}

func (w *Window) apiContentRectForFrameRect(frameRect geom.Rect) geom.Rect {
	if hw := w.wnd.hw; hw != nil {
		return hw.contentRectForFrameRect(frameRect)
	}
	return w.nativeContentRectForFrameRect(frameRect)
}

func (w *Window) apiSetContentRect(rect geom.Rect) {
	if hw := w.wnd.hw; hw != nil {
		hw.setContentRect(rect)
		return
	}
	w.nativeSetContentRect(rect)
}

// apiPointToScreen converts pt from the window's content coordinates into the space window rects use, which is the one
// SetContentRect takes and Display.apiUsableInWindowUnits returns. On Windows that space places a window at a raw-pixel
// position while sizing it in logical units, so the offset is scaled by the backing scale before it is added to the
// content origin; everywhere else the space is logical throughout.
func (w *Window) apiPointToScreen(pt geom.Point) geom.Point {
	if hw := w.wnd.hw; hw != nil {
		return hw.pointToScreen(pt)
	}
	return w.nativePointToScreen(pt)
}

// apiPointFromScreen is the inverse of apiPointToScreen.
func (w *Window) apiPointFromScreen(pt geom.Point) geom.Point {
	if hw := w.wnd.hw; hw != nil {
		return hw.pointFromScreen(pt)
	}
	return w.nativePointFromScreen(pt)
}

// apiMenuStackChanged is called on a window whose menu stack has just gained its first popup menu window (open is
// true) or lost its last one.
func (w *Window) apiMenuStackChanged(open bool) {
	if hw := w.wnd.hw; hw != nil {
		hw.menuStackChanged(open)
		return
	}
	w.nativeMenuStackChanged(open)
}

// apiSuggestionsChanged is called on a top-level window whose field suggestions have just been shown (showing is true)
// or hidden, so that a platform can watch for the presses outside the application's windows that hide them, as it does
// for an open menu stack.
func (w *Window) apiSuggestionsChanged(showing bool) {
	if hw := w.wnd.hw; hw != nil {
		hw.suggestionsChanged(showing)
		return
	}
	w.nativeSuggestionsChanged(showing)
}

// apiCurrentKeyModifiers is reached through Window.CurrentKeyModifiers, which is not guarded by IsValid(), from windows
// that were never initialized — the hand-built &Window{} some tests use — so it must not assume w.wnd exists. None of
// the native implementations look at w.wnd; only the headless dispatch needs it, and headlessWindowFor tolerates its
// absence.
func (w *Window) apiCurrentKeyModifiers() mod.Modifiers {
	if hw := headlessWindowFor(w); hw != nil {
		return hw.currentKeyModifiers()
	}
	return w.nativeCurrentKeyModifiers()
}

func (w *Window) apiUpdateFrameTheme() {
	if hw := w.wnd.hw; hw != nil {
		hw.updateFrameTheme()
		return
	}
	w.nativeUpdateFrameTheme()
}

func (w *Window) apiUpdateCursorImage() {
	if hw := w.wnd.hw; hw != nil {
		hw.updateCursorImage()
		return
	}
	w.nativeUpdateCursorImage()
}

func (w *Window) apiCursorInContentArea() bool {
	if hw := w.wnd.hw; hw != nil {
		return hw.cursorInContentArea()
	}
	return w.nativeCursorInContentArea()
}

func (w *Window) apiCursorPosition() geom.Point {
	if hw := w.wnd.hw; hw != nil {
		return hw.cursorPosition()
	}
	return w.nativeCursorPosition()
}

func (w *Window) apiBackingScale() geom.Point {
	if hw := w.wnd.hw; hw != nil {
		return hw.backingScale()
	}
	return w.nativeBackingScale()
}

// apiTextSettings returns the platform's subpixel layout, gamma and contrast for the display the window is on, and
// whether that answer is final, as apiTextPixelGeometry's is.
func (w *Window) apiTextSettings() (geometry PixelGeometry, gamma, contrast float32, final bool) {
	if hw := w.wnd.hw; hw != nil {
		return hw.textSettings()
	}
	return w.nativeTextSettings()
}

func (w *Window) apiMinimize() {
	if hw := w.wnd.hw; hw != nil {
		hw.minimize()
		return
	}
	w.nativeMinimize()
}

func (w *Window) apiMaximize() {
	if hw := w.wnd.hw; hw != nil {
		hw.maximize()
		return
	}
	w.nativeMaximize()
}

func (w *Window) apiAcquireFocusAndBringToFront() {
	if hw := w.wnd.hw; hw != nil {
		hw.acquireFocusAndBringToFront()
		return
	}
	w.nativeAcquireFocusAndBringToFront()
}

// apiCancelMouseCapture releases any hold on the pointer that a press in this window installed, without waiting for
// the release that would normally end it. See cancelPressesForModal.
func (w *Window) apiCancelMouseCapture() {
	if hw := w.wnd.hw; hw != nil {
		hw.cancelMouseCapture()
		return
	}
	w.nativeCancelMouseCapture()
}

func (w *Window) apiVisible() bool {
	if hw := w.wnd.hw; hw != nil {
		return hw.isVisible()
	}
	return w.nativeVisible()
}

func (w *Window) apiShow() {
	if hw := w.wnd.hw; hw != nil {
		hw.show()
		return
	}
	w.nativeShow()
}

func (w *Window) apiHide() {
	if hw := w.wnd.hw; hw != nil {
		hw.hide()
		return
	}
	w.nativeHide()
}

func (w *Window) apiStartDrag(img *Image, origin geom.Point, opMask drag.Op, data ...drag.Data) {
	if hw := w.wnd.hw; hw != nil {
		hw.startDrag(img, origin, opMask, data...)
		return
	}
	w.nativeStartDrag(img, origin, opMask, data...)
}

// apiStartDragRefused reports a StartDrag turned down because a drag this application started is still in progress.
// The headless screen records it for Errors(), as it records the same refusal made from its own drag loop; the
// platforms are never reached in this state and have nothing to say about it.
func (w *Window) apiStartDragRefused() {
	if hw := w.wnd.hw; hw != nil {
		hw.startDragRefused()
	}
}

func (w *Window) apiUpdateRegisteredDragTypes(types []*uti.DataType) {
	if hw := w.wnd.hw; hw != nil {
		hw.updateRegisteredDragTypes(types)
		return
	}
	w.nativeUpdateRegisteredDragTypes(types)
}

func (w *Window) apiPresentCPUPixels(pixels *raster.Pixmap) {
	if hw := w.wnd.hw; hw != nil {
		hw.presentCPUPixels(pixels)
		return
	}
	w.nativePresentCPUPixels(pixels)
}

// Accessibility. The per-window wrappers dispatch on the window's own hw field, as the rest of the window wrappers do,
// so a window goes on talking to the backend it was created with. apiAccessibilityAnnounce has no window to ask, since
// what it speaks belongs to the application rather than to any one window, so it dispatches on the active session.

func (w *Window) apiAccessibilityPublish(tree *accessibility.Tree, events []accessibility.Event) {
	if hw := w.wnd.hw; hw != nil {
		hw.accessibilityPublish(tree, events)
		return
	}
	w.nativeAccessibilityPublish(tree, events)
}

// apiAccessibilityGeometryChanged is called by the platform window code when the window has moved, resized or changed
// backing scale without anything being redrawn, since the screen coordinates an assistive technology is given depend on
// all three.
func (w *Window) apiAccessibilityGeometryChanged() {
	if hw := w.wnd.hw; hw != nil {
		hw.accessibilityGeometryChanged()
		return
	}
	w.nativeAccessibilityGeometryChanged()
}

func (w *Window) apiAccessibilityShutdown() {
	if hw := w.wnd.hw; hw != nil {
		hw.accessibilityShutdown()
		return
	}
	w.nativeAccessibilityShutdown()
}

// apiAccessibilityWindowHidden is called by the event loop when a window it has described is found hidden or minimized.
// It reports whether the window was withdrawn from what an assistive technology holds, which is a platform's decision:
// one where the application itself lists its windows has to take a window that is no longer on the screen out of that
// list, while one where the system lists them keeps what was built so that the window is still known when it is shown
// again. A window that was withdrawn is described afresh when it is next drawn.
//
// This is the one place the headless backend does not stand in for all three platforms, since there is no answer that
// would. It withdraws, as Linux does and as macOS and Windows do not, because withdrawing is the behavior with
// something to assert on: a test can watch the description go and come back, where the other answer is the absence of
// any change at all. An application's own headless test therefore pins what Linux does with a hidden window rather
// than what every platform does, and a test of that behavior should say which platform it is about.
func (w *Window) apiAccessibilityWindowHidden() bool {
	if hw := w.wnd.hw; hw != nil {
		hw.accessibilityShutdown()
		return true
	}
	return w.nativeAccessibilityWindowHidden()
}

// apiAccessibilityAnnounce hands text to whatever is speaking for the session. Every path to an announcement arrives
// here — AnnounceForAccessibility's direct call from the UI thread and the task it queues from any other goroutine —
// which is why the promise that nothing is spoken while no assistive technology is being served is kept here rather
// than only where the announcement was made: a task queued a moment before SetAccessibilityEnabled(false), or before
// the platform adapter was torn down, runs after both, and the headless adapter would record it while macOS would post
// it to an element that no longer exists.
func apiAccessibilityAnnounce(text string) {
	if !accessibilityActive.Load() {
		return
	}
	if hs := activeHeadless(); hs != nil {
		hs.accessibilityAnnounce(text)
		return
	}
	nativeAccessibilityAnnounce(text)
}

// apiAccessibilityEnabledChanged tells the platform that SetAccessibilityEnabled has refused accessibility support or
// lifted that refusal, for a platform that has to stop or restart something of its own in response. A headless session
// has nothing of the kind.
func apiAccessibilityEnabledChanged(enabled bool) {
	if activeHeadless() != nil {
		return
	}
	nativeAccessibilityEnabledChanged(enabled)
}

// OpenGL contexts. The native methods are defined on *nativeGLContext and reached here through the embedded field. Each
// of these dispatches on the context's own headless flag, as the window methods above dispatch on the window's hw, so a
// context created against the OS goes on talking to it however it is torn down. A headless session forces CPU rendering
// for its whole life, so NewWindow never creates a context and Window.draw never reaches the swap; these guards exist
// so the promise is explicit rather than depending on that reasoning holding.

func (c *apiGLContext) apiCreate(wnd *Window) error {
	if c.headless {
		return nil
	}
	return c.nativeCreate(wnd)
}

func (c *apiGLContext) apiMakeCurrent() {
	if c.headless {
		return
	}
	c.nativeMakeCurrent()
}

func (c *apiGLContext) apiReleaseCurrent() {
	if c.headless {
		return
	}
	c.nativeReleaseCurrent()
}

func (c *apiGLContext) apiSwapBuffers() {
	if c.headless {
		return
	}
	c.nativeSwapBuffers()
}

func (c *apiGLContext) apiDestroy() {
	if c.headless {
		return
	}
	c.nativeDestroy()
}
