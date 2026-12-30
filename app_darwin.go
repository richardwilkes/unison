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
	"slices"
	"sync"
	"time"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/unison/internal/cocoa"
)

var (
	macPendingFilesLock   sync.Mutex
	macPendingFilesToOpen []string
	macMayIssueFileOpens  bool
)

func nativeBeginStartup() error {
	if err := macInstallAppDelegate(); err != nil {
		return err
	}
	nativeFillKeyCodes()
	macInitWindowCallbacks()
	cocoa.FinishLaunching()
	return nil
}

// macInstallAppDelegate points the app delegate callbacks at their handlers and installs the delegate. It is shared by
// nativeBeginStartup and nativeFilesRequestedAtLaunch, and may be called more than once, as happens when an application
// calls FilesRequestedAtLaunch and then Start: cocoa.InstallMacAppDelegate replaces any prior installation.
func macInstallAppDelegate() error {
	// System-initiated termination (e.g. Dock -> Quit, logout) takes the same path as the in-app Quit menu item, so
	// the AllowQuitCallback and per-window AllowCloseCallback vetoes are honored for both. The delegate always reports
	// NSTerminateCancel to AppKit, so when the request is permitted, AttemptQuit is responsible for actually exiting.
	cocoa.AppShouldTerminateCallback = AttemptQuit
	cocoa.AppDidChangeScreenParameters = func() {
		for _, w := range windowList {
			w.glCtx.ctx.Update()
		}
	}
	cocoa.AppDidFinishLaunchingCallback = func() {
		cocoa.PostEmptyEvent()
		cocoa.StopMainEventLoop()
	}
	cocoa.OpenFilesCallback = macOpenFilesRequested
	// NOTE: Two additional app delegate callbacks exist: AppWillFinishLaunchingCallback and AppDidHideCallback.
	return cocoa.InstallMacAppDelegate()
}

// nativeFilesRequestedAtLaunch performs the part of startup that lets AppKit finish launching the application, then
// returns the files it was asked to open in the process. Documents handed to the application by the Finder or
// LaunchServices arrive as an Apple Event, which AppKit turns into the delegate's application:openURLs: during the
// finish-launching processing [NSApp run] performs, before it sends applicationDidFinishLaunching:. Since the
// AppDidFinishLaunchingCallback installed by macInstallAppDelegate stops the loop, by the time
// cocoa.RunUntilFinishedLaunching returns, macOpenFilesRequested has already buffered any such request. A later Start
// repeats both steps harmlessly: the delegate is simply reinstalled, and RunUntilFinishedLaunching does nothing the
// second time, since the application then reports isFinishedLaunching. The activation policy is deliberately left alone
// here; that remains the job of cocoa.FinishLaunching, which only Start calls.
func nativeFilesRequestedAtLaunch() []string {
	if err := macInstallAppDelegate(); err != nil {
		errs.Log(err)
		return nil
	}
	cocoa.RunUntilFinishedLaunching()
	return macFilesRequestedAtLaunch()
}

// macFilesRequestedAtLaunch returns a copy of the buffered open-files requests. The buffer itself is left intact, so
// that nativeFinalFinishStartup still delivers its contents to the OpenFilesCallback should Start be called later.
func macFilesRequestedAtLaunch() []string {
	macPendingFilesLock.Lock()
	defer macPendingFilesLock.Unlock()
	return slices.Clone(macPendingFilesToOpen)
}

func nativeLateInit() {
	cocoa.InstallSystemThemeChangedCallback(ThemeChanged)
	macInitAccessibilityCallbacks()
}

// macOpenFilesRequested is installed as cocoa.OpenFilesCallback. Until nativeFinalFinishStartup marks startup as
// complete, requests are buffered; afterward they are routed to the user's callback via the task queue. The decision
// is made under macPendingFilesLock, but InvokeTask is called outside it so the lock is never held while other
// package machinery runs.
func macOpenFilesRequested(paths []string) {
	macPendingFilesLock.Lock()
	mayIssue := macMayIssueFileOpens
	if !mayIssue {
		macPendingFilesToOpen = append(macPendingFilesToOpen, paths...)
	}
	macPendingFilesLock.Unlock()
	if mayIssue {
		InvokeTask(func() {
			if openFilesCallback != nil {
				openFilesCallback(paths)
			}
		})
	}
}

func nativeFinalFinishStartup() {
	macPendingFilesLock.Lock()
	macMayIssueFileOpens = true
	paths := macPendingFilesToOpen
	macPendingFilesToOpen = nil
	macPendingFilesLock.Unlock()
	// The callback must be invoked without holding macPendingFilesLock: if it pumps events (e.g. via RunModal) and
	// AppKit delivers another open-files request during the nested loop, macOpenFilesRequested would re-lock the
	// same non-reentrant mutex on the same thread and self-deadlock.
	if len(paths) != 0 && openFilesCallback != nil {
		openFilesCallback(paths)
	}
}

func nativeTerminate() error {
	cocoa.UninstallMacAppDelegate()
	return nil
}

func nativeBeep() {
	cocoa.Beep()
}

func nativeIsColorModeTrackingPossible() bool {
	return true
}

func nativeIsDarkModeEnabled() bool {
	return cocoa.IsDarkModeEnabled()
}

// nativeDefaultTextGamma is the font stack's own default, the sRGB curve with a contrast of 0.5. It only comes into
// play where subpixel text is asked for through SetTextPixelGeometry or TextPixelGeometryEnvKey: text is otherwise
// anti-aliased in grayscale on macOS, which the correction does not apply to.
func nativeDefaultTextGamma() (gamma, contrast float32) {
	return 0, 0.5
}

// nativeTextPixelGeometry reports no subpixel layout, which leaves text anti-aliased in grayscale. That is what macOS
// itself has drawn since it dropped subpixel anti-aliasing in 10.14, there is no public API that gives a panel's
// layout, and on the Retina displays most Macs have there is nothing left for it to improve.
func nativeTextPixelGeometry() (geometry PixelGeometry, final bool) {
	return PixelGeometryUnknown, true
}

// nativeTextFitting is none, as Core Text does no hinting and spaces glyphs as designed.
func nativeTextFitting() *textFitting {
	return unhintedText()
}

func nativeDoubleClickInterval() time.Duration {
	return cocoa.DoubleClickInterval()
}

func nativeWaitEvents() {
	cocoa.WaitEvents()
}

func nativePostEmptyEvent() {
	if platformInited.Load() {
		cocoa.PostEmptyEvent()
	}
}

// nativeWithAutoreleasePool runs f inside its own autorelease pool, so AppKit-internal objects autoreleased by the
// msgSends f performs (InvokeTask callbacks, window draws) are reclaimed when f returns instead of accumulating on
// the thread until process exit.
func nativeWithAutoreleasePool(f func()) {
	cocoa.WithPool(f)
}
