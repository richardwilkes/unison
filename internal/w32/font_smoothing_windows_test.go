// Copyright (c) 2021-2027 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package w32

import (
	"testing"
	"unsafe"

	"github.com/richardwilkes/toolbox/v3/check"
	"golang.org/x/sys/windows"
)

// TestPrimaryDisplayOrientation verifies that the current display mode can be read back, which EnumDisplaySettingsW
// refuses to do unless DEVMODEW is laid out and sized as it expects.
func TestPrimaryDisplayOrientation(t *testing.T) {
	c := check.New(t)
	var mode DEVMODEW
	mode.Size = uint16(unsafe.Sizeof(mode))
	ret, _, _ := enumDisplaySettingsWProc.Call(0, ENUM_CURRENT_SETTINGS, uintptr(unsafe.Pointer(&mode))) //nolint:errcheck // The result is enough.
	if ret&0xff == 0 {
		t.Skip("no display to query")
	}
	c.True(mode.PelsWidth > 0)
	c.True(mode.PelsHeight > 0)
	c.True(mode.DisplayOrientation <= DMDO_270)
	c.Equal(mode.DisplayOrientation, PrimaryDisplayOrientation())
}

// TestDisplayOrientation verifies that the primary display named by its device reports the rotation it reports
// unnamed, and that a device no display has reports none.
func TestDisplayOrientation(t *testing.T) {
	c := check.New(t)
	var device DISPLAY_DEVICEW
	primary := ""
	for i := uint32(0); EnumDisplayDevicesW("", i, 0, &device); i++ {
		if device.StateFlags&DISPLAY_DEVICE_PRIMARY_DEVICE != 0 {
			primary = windows.UTF16ToString(device.DeviceName[:])
			break
		}
	}
	if primary == "" {
		t.Skip("no primary display")
	}
	c.Equal(PrimaryDisplayOrientation(), DisplayOrientation(primary))
	c.Equal(uint32(DMDO_DEFAULT), DisplayOrientation(`\\.\NO_SUCH_DISPLAY`))
}
