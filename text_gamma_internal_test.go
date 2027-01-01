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
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
)

// TestParseTextGamma verifies the values TextGammaEnvKey accepts: a gamma, or a gamma and a contrast, neither negative.
func TestParseTextGamma(t *testing.T) {
	c := check.New(t)
	for _, test := range []struct {
		value    string
		gamma    float32
		contrast float32
		ok       bool
	}{
		{value: "1.7", gamma: 1.7, ok: true},
		{value: "0", ok: true},
		{value: "1.8,0.5", gamma: 1.8, contrast: 0.5, ok: true},
		{value: " 2.2 , 1 ", gamma: 2.2, contrast: 1, ok: true},
		{value: ""},
		{value: "srgb"},
		{value: "1.8,"},
		{value: "1.8,0.5,1"},
		{value: "-1"},
		{value: "1.8,-0.5"},
		{value: "NaN"},
		{value: "Inf"},
	} {
		gamma, contrast, ok := parseTextGamma(test.value)
		c.Equal(test.ok, ok, "%q", test.value)
		c.Equal(test.gamma, gamma, "%q", test.value)
		c.Equal(test.contrast, contrast, "%q", test.value)
	}
}
