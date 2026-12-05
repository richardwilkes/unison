// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package w32

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	enumDisplaySettingsWProc  = user32.NewProc("EnumDisplaySettingsW")
	systemParametersInfoWProc = user32.NewProc("SystemParametersInfoW")
)

// Font smoothing parameters for SystemParametersInfoW
// https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-systemparametersinfow
const (
	SPI_GETFONTSMOOTHING            = 0x004A
	SPI_GETFONTSMOOTHINGTYPE        = 0x200A
	SPI_GETFONTSMOOTHINGORIENTATION = 0x2012
)

// Font smoothing types, as returned for SPI_GETFONTSMOOTHINGTYPE.
const (
	FE_FONTSMOOTHINGSTANDARD  = 1
	FE_FONTSMOOTHINGCLEARTYPE = 2
)

// Font smoothing orientations, as returned for SPI_GETFONTSMOOTHINGORIENTATION.
const (
	FE_FONTSMOOTHINGORIENTATIONBGR = 0
	FE_FONTSMOOTHINGORIENTATIONRGB = 1
)

// Display orientations, as found in DEVMODEW.DisplayOrientation.
const (
	DMDO_DEFAULT = 0
	DMDO_90      = 1
	DMDO_180     = 2
	DMDO_270     = 3
)

// ENUM_CURRENT_SETTINGS asks EnumDisplaySettingsW for the mode the display is in now.
const ENUM_CURRENT_SETTINGS = 0xFFFFFFFF

// DEVMODEW https://learn.microsoft.com/en-us/windows/win32/api/wingdi/ns-wingdi-devmodew
//
// The union that follows Fields is laid out as its display member, which is the only one a display device fills in.
type DEVMODEW struct {
	DeviceName         [32]uint16
	SpecVersion        uint16
	DriverVersion      uint16
	Size               uint16
	DriverExtra        uint16
	Fields             uint32
	Position           POINT
	DisplayOrientation uint32
	DisplayFixedOutput uint32
	Color              int16
	Duplex             int16
	YResolution        int16
	TTOption           int16
	Collate            int16
	FormName           [32]uint16
	LogPixels          uint16
	BitsPerPel         uint32
	PelsWidth          uint32
	PelsHeight         uint32
	DisplayFlags       uint32
	DisplayFrequency   uint32
	ICMMethod          uint32
	ICMIntent          uint32
	MediaType          uint32
	DitherType         uint32
	Reserved1          uint32
	Reserved2          uint32
	PanningWidth       uint32
	PanningHeight      uint32
}

func systemParameterUint32(action uint32) (value uint32, ok bool) {
	//nolint:errcheck // The result is enough for our purposes, and the error is not useful.
	ret, _, _ := systemParametersInfoWProc.Call(uintptr(action), 0, uintptr(unsafe.Pointer(&value)), 0)
	return value, ret&0xff != 0
}

// FontSmoothing reports whether the system smooths the edges of screen fonts at all.
func FontSmoothing() bool {
	value, ok := systemParameterUint32(SPI_GETFONTSMOOTHING)
	return ok && value != 0
}

// FontSmoothingType returns how the system smooths screen fonts: FE_FONTSMOOTHINGSTANDARD (grayscale) or
// FE_FONTSMOOTHINGCLEARTYPE. It is only meaningful when FontSmoothing reports true.
func FontSmoothingType() uint32 {
	value, ok := systemParameterUint32(SPI_GETFONTSMOOTHINGTYPE)
	if !ok {
		return FE_FONTSMOOTHINGSTANDARD
	}
	return value
}

// FontSmoothingOrientation returns the order of the display's color stripes that ClearType is set up for:
// FE_FONTSMOOTHINGORIENTATIONRGB or FE_FONTSMOOTHINGORIENTATIONBGR.
func FontSmoothingOrientation() uint32 {
	value, ok := systemParameterUint32(SPI_GETFONTSMOOTHINGORIENTATION)
	if !ok {
		return FE_FONTSMOOTHINGORIENTATIONRGB
	}
	return value
}

// PrimaryDisplayOrientation returns how far the primary display is rotated from its natural orientation, as one of the
// DMDO_* values. DMDO_DEFAULT is returned if that cannot be determined.
func PrimaryDisplayOrientation() uint32 {
	return DisplayOrientation("")
}

// DisplayOrientation returns how far the named display device, such as \\.\DISPLAY1, is rotated from its natural
// orientation, as one of the DMDO_* values. An empty name stands for the primary display. DMDO_DEFAULT is returned if
// the rotation cannot be determined.
func DisplayOrientation(device string) uint32 {
	var name *uint16
	if device != "" {
		var err error
		if name, err = windows.UTF16PtrFromString(device); err != nil {
			return DMDO_DEFAULT
		}
	}
	var mode DEVMODEW
	mode.Size = uint16(unsafe.Sizeof(mode))
	//nolint:errcheck // The result is enough for our purposes, and the error is not useful.
	ret, _, _ := enumDisplaySettingsWProc.Call(uintptr(unsafe.Pointer(name)), ENUM_CURRENT_SETTINGS,
		uintptr(unsafe.Pointer(&mode)))
	if ret&0xff == 0 {
		return DMDO_DEFAULT
	}
	return mode.DisplayOrientation
}
