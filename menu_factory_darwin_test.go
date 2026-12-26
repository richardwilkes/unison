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

	"github.com/ebitengine/purego/objc"
	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/unison/internal/cocoa"
)

// TestMacMenuUpdaterReceivesID verifies that the Menu handed to an updater callback carries the id the menu was
// created with, so updaters that dispatch on Menu.ID() work on macOS just as they do with the in-window menus.
func TestMacMenuUpdaterReceivesID(t *testing.T) {
	c := check.New(t)
	f := &macMenuFactory{}
	var got Menu
	u := f.wrapUpdater(42, func(m Menu) { got = m })
	c.NotNil(u)
	u(cocoa.Menu(0))
	c.NotNil(got)
	c.Equal(42, got.ID())
	c.True(got.Factory() == MenuFactory(f))
	c.True(f.wrapUpdater(42, nil) == nil)
	// Wrappers handed to updaters merely navigate a menu the tree owns, so they must never own the reference —
	// otherwise an updater calling Dispose would release a menu out from under its parent item.
	if mm, ok := got.(*macMenu); ok {
		c.False(mm.owned)
	}
}

// TestMacMenuDisposeOwnership verifies the Dispose ownership contract: only a wrapper that owns its menu's reference
// releases it, exactly once, while Dispose of a borrowed wrapper (e.g. one obtained via SubMenu) is a no-op left to
// the owning tree's root.
func TestMacMenuDisposeOwnership(t *testing.T) {
	c := check.New(t)
	m := &macMenu{owned: true}
	m.Dispose()
	c.False(m.owned)
	m.Dispose() // a second Dispose must not release again
	borrowed := &macMenu{}
	c.NotPanics(func() { borrowed.Dispose() })
	c.False(borrowed.owned)
}

// TestMacMenuItemOutlivesMenuUntilHandled verifies that an item chosen from a menu stays usable until its handler has
// run. The handler runs from the task queue, and a contextual menu is disposed of before that, as soon as it closes.
// This test mutates the global task queue and therefore must not call t.Parallel.
func TestMacMenuItemOutlivesMenuUntilHandled(t *testing.T) {
	c := check.New(t)
	resetTaskQueue()
	withRecoveryCallback(t, func(err error) { c.NoError(err) })

	f := &macMenuFactory{}
	menu := f.NewMenu(1, "", nil)
	var title string
	item := f.NewItem(2, "Item", KeyBinding{}, nil, func(mi MenuItem) { title = mi.Title() })
	menu.InsertItem(-1, item)
	mi, ok := item.(*macMenuItem)
	if !ok {
		t.Fatalf("the factory made a %T, not a *macMenuItem", item)
	}
	native := objc.ID(mi.item)
	retainCount := func() uint64 { return objc.Send[uint64](native, cocoa.Sel("retainCount")) }
	before := retainCount()
	// Choosing an item has AppKit send the item's action to its target.
	native.Send(cocoa.Sel("target")).Send(objc.Send[objc.SEL](native, cocoa.Sel("action")), native)
	if retainCount() <= before {
		t.Fatal("a chosen item must be retained until its handler has run")
	}
	menu.Dispose()
	drainTasks()
	c.Equal("Item", title)
}
