// Code generated from "enum.go.tmpl" - DO NOT EDIT.

// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package hinting

import (
	"strings"

	"github.com/richardwilkes/toolbox/v3/i18n"
)

// Possible values.
const (
	None      Enum = iota // Not at all, as on macOS
	Classic               // With the font's instructions, as FreeType runs them on Linux
	ClearType             // With the font's instructions, as DirectWrite runs them for ClearType
)

// All possible values.
var All = []Enum{
	None,
	Classic,
	ClearType,
}

// Enum holds the way glyphs are fitted to the pixel grid.
type Enum byte

// EnsureValid ensures this is of a known value.
func (e Enum) EnsureValid() Enum {
	if e <= ClearType {
		return e
	}
	return None
}

// Key returns the key used in serialization.
func (e Enum) Key() string {
	switch e {
	case None:
		return "none"
	case Classic:
		return "classic"
	case ClearType:
		return "cleartype"
	default:
		return None.Key()
	}
}

// String implements fmt.Stringer.
func (e Enum) String() string {
	switch e {
	case None:
		return i18n.Text("None")
	case Classic:
		return i18n.Text("Classic")
	case ClearType:
		return i18n.Text("ClearType")
	default:
		return None.String()
	}
}

// MarshalText implements the encoding.TextMarshaler interface.
func (e Enum) MarshalText() (text []byte, err error) {
	return []byte(e.Key()), nil
}

// UnmarshalText implements the encoding.TextUnmarshaler interface.
func (e *Enum) UnmarshalText(text []byte) error {
	*e = Extract(string(text))
	return nil
}

// Extract the value from a string.
func Extract(str string) Enum {
	for _, e := range All {
		if strings.EqualFold(e.Key(), str) {
			return e
		}
	}
	return None
}
