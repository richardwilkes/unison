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
	"strings"

	"github.com/richardwilkes/unison/internal/w32"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The ClearType settings DirectWrite falls back to where the ClearType tuner has never been run.
const (
	w32DefaultClearTypeGamma    = 1.8
	w32DefaultClearTypeContrast = 0.5
)

// The names of the values the ClearType tuner records for each display.
const (
	w32ClearTypeGammaLevel            = "GammaLevel"
	w32ClearTypeEnhancedContrastLevel = "EnhancedContrastLevel"
	w32ClearTypePixelStructure        = "PixelStructure"
	w32ClearTypeLevel                 = "ClearTypeLevel"
)

// w32ClearType is what the ClearType tuner has recorded for a display. These are the settings DirectWrite draws with,
// kept per display under Software\Microsoft\Avalon.Graphics, and they are finer than the system-wide font smoothing
// parameters GDI uses: they carry a gamma and a contrast, and a subpixel layout for each display.
type w32ClearType struct {
	// gamma and contrast are DirectWrite's gamma and enhanced contrast, already defaulted when not recorded.
	gamma, contrast float32
	// pixelStructure is 0 for a display with no usable subpixel layout, 1 for RGB stripes and 2 for BGR. It is -1 when
	// not recorded.
	pixelStructure int
	// level is how much color ClearType uses, from 0, which is grayscale, through 100. It is -1 when not recorded.
	level int
}

// w32PrimaryDisplayName returns the name of the primary display device without its device namespace prefix, such as
// DISPLAY1, which is what its settings are filed under. It is empty if there is no primary display.
func w32PrimaryDisplayName() string {
	var device w32.DISPLAY_DEVICEW
	for i := uint32(0); w32.EnumDisplayDevicesW("", i, 0, &device); i++ {
		if device.StateFlags&w32.DISPLAY_DEVICE_PRIMARY_DEVICE != 0 {
			return strings.TrimPrefix(windows.UTF16ToString(device.DeviceName[:]), `\\.\`)
		}
	}
	return ""
}

// w32TextSettings is what text on one display is drawn with: the subpixel layout ClearType is set up for there, and the
// gamma and contrast that bring text closest to what DirectWrite draws with that display's settings.
type w32TextSettings struct {
	gamma    float32
	contrast float32
	geometry PixelGeometry
}

// w32MonitorTextSettings reads the text settings of the display a monitor handle stands for.
func w32MonitorTextSettings(monitor w32.HMONITOR) w32TextSettings {
	if device := w32.MonitorDeviceName(monitor); device != "" {
		return w32DisplayTextSettings(strings.TrimPrefix(device, `\\.\`), w32.DisplayOrientation(device))
	}
	return w32DisplayTextSettings(w32PrimaryDisplayName(), w32.PrimaryDisplayOrientation())
}

// w32DisplayTextSettings reads the text settings of the display device of the given name, such as DISPLAY1, rotated by
// the given DMDO_* value.
func w32DisplayTextSettings(name string, rotation uint32) w32TextSettings {
	tuned := w32ReadClearType(name)
	gamma, contrast := w32TextGamma(tuned.gamma, tuned.contrast)
	return w32TextSettings{
		gamma:    gamma,
		contrast: contrast,
		geometry: w32TextPixelGeometry(w32.FontSmoothing(), w32.FontSmoothingType(), w32.FontSmoothingOrientation(),
			rotation, tuned),
	}
}

// w32TextGamma converts a ClearType gamma and enhanced contrast, as the ClearType tuner stores them, to the gamma and
// contrast SetTextGamma would have to be given for text to come out as DirectWrite draws it.
//
// The numbers cannot be used as they are, because the two do different things with them. DirectWrite blends against the
// background that is actually there, where the correcting tables here are built without knowing it and assume the
// inverse of the text color, which is right for black on white and overshoots for light text on anything but pure
// black. Its contrast curve has a different shape, and fades out with the luminance of the text rather than per
// channel, from full strength at a luminance of one half to none at three quarters. The conversion is a fit:
// DirectWrite's rendering of hinted text was measured over the tuner's gammas, 1.0 to 2.2, and contrasts from 0 to 2,
// and for each setting the table parameters were found that come closest to it over a set of text and background colors
// typical of an interface, light and dark.
//
// It is close rather than exact. Text of a middling brightness on a dark background comes out around 15% lighter than
// DirectWrite draws it whatever the parameters, since the tables correct such text hardly at all, and contrasts above
// 2 are beyond what the tables can express.
func w32TextGamma(gamma, enhancedContrast float32) (tableGamma, tableContrast float32) {
	return 1 + 0.8*(gamma-1), min(enhancedContrast/(1+enhancedContrast/2), 1)
}

// w32ReadClearType reads the ClearType settings of the display device of the given name, such as DISPLAY1. A value the
// user's own settings do not hold is taken from the machine's, where the tuner records some of them too, and one
// neither holds is DirectWrite's default. As in DirectWrite, the primary display's record stands in for a missing one
// separately in the user's settings and in the machine's, so the user's record of the primary display wins over the
// machine's record of the display asked for.
func w32ReadClearType(name string) w32ClearType {
	values := make(map[string]uint64)
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		if !w32ReadClearTypeRecord(root, name, values) {
			w32ReadClearTypeRecord(root, w32PrimaryDisplayName(), values)
		}
	}
	return w32ClearTypeFromValues(values)
}

// w32ReadClearTypeRecord adds what the tuner recorded under root for the named display to values, replacing what is
// there, and reports whether there is such a record.
func w32ReadClearTypeRecord(root registry.Key, name string, values map[string]uint64) bool {
	if name == "" {
		return false
	}
	k, err := registry.OpenKey(root, `Software\Microsoft\Avalon.Graphics\`+name, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	for _, value := range []string{w32ClearTypeGammaLevel, w32ClearTypeEnhancedContrastLevel, w32ClearTypePixelStructure, w32ClearTypeLevel} {
		if v, _, valueErr := k.GetIntegerValue(value); valueErr == nil {
			values[value] = v
		}
	}
	//nolint:errcheck // Nothing useful can be done about a failure to close a key that was only read.
	k.Close()
	return true
}

// w32ClearTypeFromValues interprets the registry values of a display's ClearType settings the way DirectWrite does:
// the gamma is stored in thousandths and ignored outside 1 to 2.2, the contrast and level in hundredths.
func w32ClearTypeFromValues(values map[string]uint64) w32ClearType {
	settings := w32ClearType{
		gamma:          w32DefaultClearTypeGamma,
		contrast:       w32DefaultClearTypeContrast,
		pixelStructure: -1,
		level:          -1,
	}
	if v, ok := values[w32ClearTypeGammaLevel]; ok && v >= 1000 && v <= 2200 {
		settings.gamma = float32(v) / 1000
	}
	if v, ok := values[w32ClearTypeEnhancedContrastLevel]; ok && v <= 1000 {
		settings.contrast = float32(v) / 100
	}
	if v, ok := values[w32ClearTypePixelStructure]; ok && v <= 2 {
		settings.pixelStructure = int(v)
	}
	if v, ok := values[w32ClearTypeLevel]; ok && v <= 100 {
		settings.level = int(v)
	}
	return settings
}
