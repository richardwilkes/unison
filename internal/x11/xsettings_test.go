// Copyright (c) 2021-2027 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package x11

import (
	"encoding/binary"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
)

// xSettingsBlob builds an XSETTINGS property value in the given byte order from integer and string settings.
func xSettingsBlob(order binary.AppendByteOrder, ints map[string]uint32, strs map[string]string) []byte {
	b := []byte{0, 0, 0, 0}
	if order == binary.AppendByteOrder(binary.BigEndian) {
		b[0] = 1
	}
	b = order.AppendUint32(b, 1) // serial
	b = order.AppendUint32(b, uint32(len(ints)+len(strs)))
	header := func(settingType byte, name string) {
		b = append(b, settingType, 0)
		b = order.AppendUint16(b, uint16(len(name)))
		b = append(b, name...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		b = order.AppendUint32(b, 1) // last-change-serial
	}
	for name, value := range ints {
		header(xSettingsTypeInteger, name)
		b = order.AppendUint32(b, value)
	}
	for name, value := range strs {
		header(xSettingsTypeString, name)
		b = order.AppendUint32(b, uint32(len(value)))
		b = append(b, value...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	return b
}

// TestParseXSettingsRGBA verifies that the subpixel layout a desktop publishes is read alongside its theme, in either
// byte order, and that turning anti-aliasing off overrides whatever layout is still being published with it.
func TestParseXSettingsRGBA(t *testing.T) {
	c := check.New(t)
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		dark, ok, rgba, _ := parseXSettings(xSettingsBlob(order,
			map[string]uint32{"Xft/Antialias": 1, "Xft/DPI": 98304},
			map[string]string{"Net/ThemeName": "Adwaita-dark", xSettingRGBA: "bgr", "Xft/HintStyle": "hintslight"}))
		c.True(ok)
		c.True(dark)
		c.Equal("bgr", rgba)

		// GNOME's default: grayscale anti-aliasing, published as a layout of "none".
		_, _, rgba, _ = parseXSettings(xSettingsBlob(order, map[string]uint32{"Xft/Antialias": 1},
			map[string]string{xSettingRGBA: "none"}))
		c.Equal("none", rgba)

		_, _, rgba, _ = parseXSettings(xSettingsBlob(order, map[string]uint32{"Xft/Antialias": 0},
			map[string]string{xSettingRGBA: "rgb"}))
		c.Equal("none", rgba)

		// A layout is reported even when nothing about the theme is.
		dark, ok, rgba, _ = parseXSettings(xSettingsBlob(order, nil, map[string]string{xSettingRGBA: "vrgb"}))
		c.False(ok)
		c.False(dark)
		c.Equal("vrgb", rgba)

		dark, ok, rgba, _ = parseXSettings(xSettingsBlob(order, nil, map[string]string{"Net/ThemeName": "Adwaita"}))
		c.True(ok)
		c.False(dark)
		c.Equal("", rgba)
	}
	_, ok, rgba, _ := parseXSettings(nil)
	c.False(ok)
	c.Equal("", rgba)
}

// TestParseXResourceRGBA verifies that the layout is picked out of an X resource database as xrdb stores it.
func TestParseXResourceRGBA(t *testing.T) {
	c := check.New(t)
	c.Equal("rgb", parseXResourceRGBA("Xft.dpi:\t96\nXft.antialias:\t1\nXft.hinting:\t1\nXft.rgba:\trgb\n"))
	c.Equal("vbgr", parseXResourceRGBA("Xft.rgba: VBGR"))
	c.Equal("none", parseXResourceRGBA("Xft.rgba:\tnone\n"))
	c.Equal("1", parseXResourceRGBA("Xft.rgba:\t1\n"))
	c.Equal("none", parseXResourceRGBA("Xft.rgba:\trgb\nXft.antialias:\t0\n"))
	c.Equal("", parseXResourceRGBA("Xft.dpi:\t96\nXcursor.size:\t24\n"))
	c.Equal("", parseXResourceRGBA(""))

	// Loosely bound entries count, and the closest match wins wherever it sits in the database.
	c.Equal("bgr", parseXResourceRGBA("Xft*rgba:\tbgr\n"))
	c.Equal("vrgb", parseXResourceRGBA("*rgba:\tvrgb\n"))
	c.Equal("rgb", parseXResourceRGBA("?.rgba:\trgb\n"))
	c.Equal("bgr", parseXResourceRGBA("*rgba:\trgb\nXft.rgba:\tbgr\n"))
	c.Equal("bgr", parseXResourceRGBA("Xft.rgba:\tbgr\n*rgba:\trgb\n"))
	c.Equal("bgr", parseXResourceRGBA("Xft.rgba:\tbgr\nXft*rgba:\trgb\n"))
	c.Equal("bgr", parseXResourceRGBA("*Xft*rgba:\trgb\nXft*rgba:\tbgr\n"))
	c.Equal("rgb", parseXResourceRGBA("*rgba:\tbgr\n?.rgba:\trgb\n"))
	c.Equal("bgr", parseXResourceRGBA("?.rgba:\trgb\n*Xft*rgba:\tbgr\n"))
	c.Equal("", parseXResourceRGBA("Foo.rgba:\trgb\nXft.Foo.rgba:\trgb\nrgba:\trgb\n"))

	// Anti-aliasing is turned off by any false Xft takes, and the closest match decides.
	for _, off := range []string{"0", "false", "False", "no", "N", "off", "OFF"} {
		c.Equal("none", parseXResourceRGBA("Xft.rgba:\trgb\nXft.antialias:\t"+off+"\n"), off)
	}
	for _, on := range []string{"1", "true", "yes", "on", "bogus"} {
		c.Equal("rgb", parseXResourceRGBA("Xft.rgba:\trgb\nXft.antialias:\t"+on+"\n"), on)
	}
	c.Equal("none", parseXResourceRGBA("Xft*antialias:\toff\nXft.rgba:\trgb\n"))
	c.Equal("rgb", parseXResourceRGBA("*antialias:\tfalse\nXft.antialias:\ttrue\nXft.rgba:\trgb\n"))
}

// TestParseXSettingsHintStyle verifies that the hint style a desktop publishes is read, and that turning hinting off
// overrides it.
func TestParseXSettingsHintStyle(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		ints map[string]uint32
		strs map[string]string
		want string
	}{
		{},
		{strs: map[string]string{xSettingHintStyle: "hintslight"}, want: "hintslight"},
		{ints: map[string]uint32{"Xft/Hinting": 1}, strs: map[string]string{xSettingHintStyle: "hintfull"}, want: "hintfull"},
		{ints: map[string]uint32{"Xft/Hinting": 0}, strs: map[string]string{xSettingHintStyle: "hintfull"}, want: xftHintNone},
		{ints: map[string]uint32{"Xft/Hinting": 0}, want: xftHintNone},
	} {
		_, _, _, got := parseXSettings(xSettingsBlob(binary.LittleEndian, one.ints, one.strs))
		c.Equal(one.want, got, "%v %v", one.ints, one.strs)
	}
}

// TestParseXResourceHintStyle verifies that the hint style is picked out of an X resource database.
func TestParseXResourceHintStyle(t *testing.T) {
	c := check.New(t)
	c.Equal("", parseXResourceHintStyle("Xft.dpi:\t96\nXft.hinting:\t1\n"))
	c.Equal("hintslight", parseXResourceHintStyle("Xft.hinting:\ttrue\nXft.hintstyle:\thintslight\nXft.rgba:\trgb\n"))
	c.Equal("hintfull", parseXResourceHintStyle("Xft*hintstyle: HintFull"))
	c.Equal("2", parseXResourceHintStyle("Xft.hintstyle:\t2\n"))
	c.Equal(xftHintNone, parseXResourceHintStyle("Xft.hinting:\t0\nXft.hintstyle:\thintfull\n"))
}
