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
	"math"
	"strconv"
	"strings"
)

// XSETTINGS (https://specifications.freedesktop.org/xsettings-spec/xsettings-spec-0.5.html) is the mechanism GTK-based
// desktops (GNOME on X11, Cinnamon, MATE, XFCE, Budgie, ...) use to publish their settings to applications. Those for
// text, its subpixel layout and hinting, are used on every desktop that publishes them. The GTK theme is only consulted
// as a fallback for dark-mode detection on desktops that do not implement the newer XDG Desktop Portal "color-scheme"
// appearance setting. A theme is considered dark when "Gtk/ApplicationPreferDarkTheme" is set or when the theme name
// contains "dark" or "black".

const (
	xSettingsTypeInteger = iota
	xSettingsTypeString
	xSettingsTypeColor
)

// xSettingRGBA names the setting that holds the subpixel layout for text.
const xSettingRGBA = "Xft/RGBA"

// xSettingHintStyle names the setting that holds how strongly text is hinted.
const xSettingHintStyle = "Xft/HintStyle"

// xftHintNone is the hint style of text that is not hinted.
const xftHintNone = "hintnone"

// xSettings holds the state needed to read and watch the XSETTINGS manager.
type xSettings struct {
	// rgba is the Xft/RGBA value ("rgb", "bgr", "vrgb", "vbgr" or "none"), or empty if the manager does not say.
	rgba string
	// hintStyle is the Xft/HintStyle value ("hintnone", "hintslight", "hintmedium" or "hintfull"), or empty if the
	// manager does not say.
	hintStyle string
	selection Atom
	settings  Atom
	manager   Atom
	window    WindowID
	dark      bool
	ok        bool
}

// forget drops what a manager that is gone, or can no longer be read, had published.
func (xs *xSettings) forget() {
	xs.ok = false
	xs.rgba = ""
	xs.hintStyle = ""
}

// InitXSettings locates the XSETTINGS manager, subscribes to changes on it, and reads the initial value. It is safe to
// call when no manager is present; XSettingsDark will simply report that the value is unavailable.
func (c *Conn) InitXSettings() {
	xs := &xSettings{}
	c.xset = xs
	var err error
	if xs.selection, err = c.InternAtom("_XSETTINGS_S"+strconv.Itoa(c.DefaultScreen), false); err != nil {
		return
	}
	if xs.settings, err = c.InternAtom("_XSETTINGS_SETTINGS", false); err != nil {
		return
	}
	if xs.manager, err = c.InternAtom("MANAGER", false); err == nil {
		// Watch the root window for MANAGER ClientMessages so that a restarted settings daemon (a new selection owner)
		// is picked up; without this, changes to the settings would silently be missed until the application restarted.
		// Per the XSETTINGS spec, this must be selected before the selection owner is queried so an ownership change
		// cannot slip between the two.
		c.ChangeWindowAttributes(c.RootWindow(), WindowMaskEventMask,
			&WindowCreationAttributes{EventMask: EventMaskStructureNotify})
	}
	c.resolveXSettingsManager()
}

// XSettingsHandleManagerMessage processes a MANAGER ClientMessage broadcast on the root window. When the message
// announces a new owner for this screen's XSETTINGS selection (data32[1] holds the selection atom), the manager window
// is re-resolved and the settings re-read. It returns whether the message was consumed and whether the dark-mode state
// changed as a result.
func (c *Conn) XSettingsHandleManagerMessage(ev *ClientMessageEvent) (handled, changed bool) {
	xs := c.xset
	if xs == nil || xs.manager == AtomNone || ev.Type != xs.manager || Atom(ev.Data32[1]) != xs.selection {
		return false, false
	}
	prevDark, prevOK := xs.dark, xs.ok
	c.resolveXSettingsManager()
	return true, xs.dark != prevDark || xs.ok != prevOK
}

// resolveXSettingsManager finds the current manager window, watches it for property changes, and reads its value.
func (c *Conn) resolveXSettingsManager() {
	xs := c.xset
	if xs == nil || xs.selection == AtomNone {
		return
	}
	owner, err := c.getSelectionOwner(xs.selection)
	if err != nil || owner == 0 {
		xs.window = 0
		xs.forget()
		return
	}
	xs.window = owner
	// Select for property changes on the manager window so we are notified when a setting changes.
	c.ChangeWindowAttributes(owner, WindowMaskEventMask, &WindowCreationAttributes{EventMask: EventMaskPropertyChange})
	c.readXSettings()
}

// XSettingsManagerWindow returns the current XSETTINGS manager window, or 0 if none is present.
func (c *Conn) XSettingsManagerWindow() WindowID {
	if c.xset == nil {
		return 0
	}
	return c.xset.window
}

// XSettingsDark reports the dark-mode state derived from XSETTINGS and whether it could be determined.
func (c *Conn) XSettingsDark() (dark, ok bool) {
	if c.xset == nil {
		return false, false
	}
	return c.xset.dark, c.xset.ok
}

// XSettingsRGBA returns the subpixel layout the desktop has published for text as Xft/RGBA -- "rgb", "bgr", "vrgb" or
// "vbgr", or "none" when text is to be anti-aliased in grayscale or not at all -- or the empty string if it has not
// published one.
func (c *Conn) XSettingsRGBA() string {
	if c.xset == nil {
		return ""
	}
	return c.xset.rgba
}

// XSettingsHintStyle returns the hint style the desktop has published for text as Xft/HintStyle -- "hintnone",
// "hintslight", "hintmedium" or "hintfull" -- or the empty string if it has not published one. It is "hintnone" if
// Xft/Hinting turns hinting off.
func (c *Conn) XSettingsHintStyle() string {
	if c.xset == nil {
		return ""
	}
	return c.xset.hintStyle
}

// RefreshXSettings re-reads the XSETTINGS property and reports whether the dark-mode state changed. Call this when a
// PropertyNotify is received for the manager window.
func (c *Conn) RefreshXSettings() (changed bool) {
	if c.xset == nil {
		return false
	}
	prevDark, prevOK := c.xset.dark, c.xset.ok
	c.readXSettings()
	return c.xset.dark != prevDark || c.xset.ok != prevOK
}

func (c *Conn) readXSettings() {
	xs := c.xset
	if xs == nil || xs.window == 0 {
		if xs != nil {
			xs.forget()
		}
		return
	}
	format, _, value, _, err := c.GetProperty(xs.window, xs.settings, xs.settings, 0, math.MaxUint32, false)
	if err != nil || format != 8 {
		xs.forget()
		return
	}
	xs.dark, xs.ok, xs.rgba, xs.hintStyle = parseXSettings(value)
}

// parseXSettings decodes an XSETTINGS property blob, determining whether a dark theme is active, what subpixel layout,
// if any, text is to be rendered for, and how strongly it is to be hinted. The layout and the hint style are the empty
// string when the blob does not give them.
func parseXSettings(b []byte) (dark, ok bool, rgba, hintStyle string) {
	if len(b) < 12 {
		return false, false, "", ""
	}
	littleEndian := b[0] == 0 // CARD8 byte-order: 0 = LSBFirst, 1 = MSBFirst.
	u16 := func(p int) uint16 {
		if littleEndian {
			return uint16(b[p]) | uint16(b[p+1])<<8
		}
		return uint16(b[p])<<8 | uint16(b[p+1])
	}
	u32 := func(p int) uint32 {
		if littleEndian {
			return uint32(b[p]) | uint32(b[p+1])<<8 | uint32(b[p+2])<<16 | uint32(b[p+3])<<24
		}
		return uint32(b[p])<<24 | uint32(b[p+1])<<16 | uint32(b[p+2])<<8 | uint32(b[p+3])
	}

	count := u32(8)
	pos := 12
	var preferDark, themeDark, found, noAntialias, noHinting bool
loop:
	for range count {
		if pos+4 > len(b) {
			break
		}
		settingType := b[pos]
		nameLen := int(u16(pos + 2))
		pos += 4
		if pos+nameLen > len(b) {
			break
		}
		name := string(b[pos : pos+nameLen])
		pos = align4(pos + nameLen)
		if pos+4 > len(b) { // Skip the last-change-serial.
			break
		}
		pos += 4
		switch settingType {
		case xSettingsTypeInteger:
			if pos+4 > len(b) {
				break loop
			}
			if name == "Gtk/ApplicationPreferDarkTheme" {
				preferDark = u32(pos) != 0
				found = true
			}
			if name == "Xft/Antialias" {
				noAntialias = u32(pos) == 0
			}
			if name == "Xft/Hinting" {
				noHinting = u32(pos) == 0
			}
			pos += 4
		case xSettingsTypeString:
			if pos+4 > len(b) {
				break loop
			}
			valLen := int(u32(pos))
			pos += 4
			if pos+valLen > len(b) {
				break loop
			}
			if name == "Net/ThemeName" || name == "Gtk/ThemeName" {
				s := strings.ToLower(string(b[pos : pos+valLen]))
				if strings.Contains(s, "dark") || strings.Contains(s, "black") {
					themeDark = true
				}
				found = true
			}
			if name == xSettingRGBA {
				rgba = string(b[pos : pos+valLen])
			}
			if name == xSettingHintStyle {
				hintStyle = string(b[pos : pos+valLen])
			}
			pos = align4(pos + valLen)
		case xSettingsTypeColor:
			pos += 8
		default:
			return false, false, "", "" // Unknown setting type; we cannot safely continue parsing.
		}
	}
	if noAntialias {
		// With anti-aliasing off altogether there is nothing to place on a subpixel, whatever the layout is said to be.
		rgba = "none"
	}
	if noHinting {
		hintStyle = xftHintNone
	}
	if !found {
		return false, false, rgba, hintStyle
	}
	return preferDark || themeDark, true, rgba, hintStyle
}

// XResourceRGBA returns the subpixel layout given for text by the Xft.rgba X resource, which is where KDE and a
// hand-written ~/.Xresources put it, in the same terms as XSettingsRGBA or as fontconfig's number for it, 1 to 5. It is
// "none" if the Xft.antialias resource turns anti-aliasing off, and the empty string if the layout is not set.
func (c *Conn) XResourceRGBA() string {
	return parseXResourceRGBA(c.xResources())
}

// XResourceHintStyle returns the hint style given for text by the Xft.hintstyle X resource, in the same terms as
// XSettingsHintStyle or as fontconfig's number for it, 0 to 3. It is "hintnone" if the Xft.hinting resource turns
// hinting off, and the empty string if the style is not set.
func (c *Conn) XResourceHintStyle() string {
	return parseXResourceHintStyle(c.xResources())
}

// xResources returns the text of the X resource database, or the empty string if there is none.
func (c *Conn) xResources() string {
	format, actualPropertyType, value, _, err := c.GetProperty(c.RootWindow(), AtomResourceManager, AtomString, 0,
		100_000_000, false)
	if err != nil || format != 8 || actualPropertyType != AtomString {
		return ""
	}
	return string(value)
}

// parseXResourceRGBA picks the subpixel layout out of the text of an X resource database.
func parseXResourceRGBA(resources string) string {
	if xftFalse(xftResource(resources, "antialias")) {
		return "none"
	}
	return strings.ToLower(xftResource(resources, "rgba"))
}

// parseXResourceHintStyle picks the hint style out of the text of an X resource database.
func parseXResourceHintStyle(resources string) string {
	if xftFalse(xftResource(resources, "hinting")) {
		return xftHintNone
	}
	return strings.ToLower(xftResource(resources, "hintstyle"))
}

// xftResource returns the value the text of an X resource database gives for Xft.option, read as Xft does: from the
// entry that matches it most closely, which may bind it loosely, as Xft*option or *option do. It is the empty string if
// there is none.
func xftResource(resources, option string) string {
	var value string
	bestRank := -1
	for line := range strings.SplitSeq(resources, "\n") {
		if name, v, ok := strings.Cut(line, ":"); ok {
			if rank, matched := xftResourceRank(strings.TrimSpace(name), option); matched && rank >= bestRank {
				value, bestRank = strings.TrimSpace(v), rank
			}
		}
	}
	return value
}

// xftResourceRank reports whether the resource specifier name matches the resource Xft looks up as Xft.option, and how
// closely, the highest rank being the entry an X resource database prefers. Its precedence rules go level by level:
// naming the level beats "?", which beats eliding the level through a loose binding, and between those a tight binding
// beats a loose one. Only names are matched, not classes.
func xftResourceRank(name, option string) (rank int, ok bool) {
	type part struct {
		component string
		loose     bool
	}
	var parts []part
	loose := false
	for name != "" {
		i := strings.IndexAny(name, ".*")
		if i == 0 {
			loose = loose || name[0] == '*'
			name = name[1:]
			continue
		}
		if i < 0 {
			i = len(name)
		}
		parts = append(parts, part{component: name[:i], loose: loose})
		loose = false
		name = name[i:]
	}
	levelScore := func(component string, loose bool) int {
		var score int
		switch component {
		case "Xft", option:
			score = 6
		case "?":
			score = 4
		default: // elided
			score = 2
		}
		if !loose {
			score++
		}
		return score
	}
	switch {
	case len(parts) == 1 && parts[0].loose && parts[0].component == option:
		return levelScore("", true)*16 + levelScore(option, true), true
	case len(parts) == 2 && (parts[0].component == "Xft" || parts[0].component == "?") && parts[1].component == option:
		return levelScore(parts[0].component, parts[0].loose)*16 + levelScore(option, parts[1].loose), true
	default:
		return 0, false
	}
}

// xftFalse reports whether value is a boolean false as Xft reads one: by its first character, f, n or 0, or by the
// first two for "off".
func xftFalse(value string) bool {
	v := strings.ToLower(value)
	return strings.HasPrefix(v, "f") || strings.HasPrefix(v, "n") || strings.HasPrefix(v, "0") ||
		strings.HasPrefix(v, "of")
}

func align4(p int) int {
	return (p + 3) &^ 3
}
