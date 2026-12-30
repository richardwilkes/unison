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

	"github.com/richardwilkes/canvas/font"
	canvassurface "github.com/richardwilkes/canvas/surface"
	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/geom"
)

// TestCPUOnlySurfaceSkipsGL verifies that a CPU-only surface renders into a raster pixmap while the rest of the process
// renders with OpenGL, without ever asking for a GL context or tripping the process-wide CPU fallback.
func TestCPUOnlySurfaceSkipsGL(t *testing.T) {
	c := check.New(t)
	saved := cpuRenderingActive
	t.Cleanup(func() { cpuRenderingActive = saved })
	cpuRenderingActive = false
	s := &surface{cpuOnly: true}
	defer s.dispose()
	cnv, err := s.prepareCanvas(geom.NewSize(4, 3), geom.NewPoint(2, 2), canvassurface.Props{})
	c.NoError(err)
	c.NotNil(cnv)
	c.True(s.context == nil, "no GL context should have been created")
	pixels := s.rasterPixmap()
	c.NotNil(pixels)
	c.Equal(int32(8), pixels.Width)
	c.Equal(int32(6), pixels.Height)
	c.False(cpuRenderingActive, "the process should not have fallen back to CPU rendering")
}

// TestTextPixelGeometryEnv verifies that TextPixelGeometryEnvKey takes Qt's four values, NONE and nothing else, and
// that what it asks for replaces what the operating system reports but not what SetTextPixelGeometry was given.
func TestTextPixelGeometryEnv(t *testing.T) {
	c := check.New(t)
	ResetTextPixelGeometry()
	defer ResetTextPixelGeometry()
	for _, test := range []struct {
		value string
		want  PixelGeometry
	}{
		{value: "RGB", want: PixelGeometryRGBH},
		{value: "BGR", want: PixelGeometryBGRH},
		{value: "VRGB", want: PixelGeometryRGBV},
		{value: "VBGR", want: PixelGeometryBGRV},
		{value: "NONE", want: PixelGeometryUnknown},
	} {
		t.Setenv(TextPixelGeometryEnvKey, test.value)
		geometry, ok := textPixelGeometryOverride(false)
		c.Equal(test.want, geometry, test.value)
		c.True(ok, test.value)
		c.Equal(test.want, TextPixelGeometry(), test.value)
		_, ok = textPixelGeometryOverride(true)
		c.False(ok, "a headless session consulted %q", test.value)
	}
	for _, value := range []string{"", "Rgb", "None", " RGB", "HRGB"} {
		t.Setenv(TextPixelGeometryEnvKey, value)
		_, ok := textPixelGeometryFromEnv()
		c.False(ok, "%q", value)
	}
	t.Setenv(TextPixelGeometryEnvKey, "RGB")
	SetTextPixelGeometry(PixelGeometryBGRV)
	c.Equal(PixelGeometryBGRV, TextPixelGeometry())
}

// TestSurfacePropsRebuildSurface verifies that a surface is created with the props it is given and is created again
// when they change, as it is for a new size, while the same props keep it.
func TestSurfacePropsRebuildSurface(t *testing.T) {
	c := check.New(t)
	withCPURendering(func() {
		s := &surface{}
		defer s.dispose()
		size := geom.NewSize(4, 3)
		scale := geom.NewPoint(1, 1)
		props := canvassurface.Props{PixelGeometry: PixelGeometryBGRH, TextGamma: font.NewTextGamma(1.8, 0.25, 1)}
		_, err := s.prepareCanvas(size, scale, props)
		c.NoError(err)
		c.Equal(props, s.raster.Props())
		first := s.surface
		_, err = s.prepareCanvas(size, scale, props)
		c.NoError(err)
		c.Equal(first, s.surface)
		other := canvassurface.Props{PixelGeometry: PixelGeometryBGRH, TextGamma: font.NewTextGamma(1, 0, 1)}
		_, err = s.prepareCanvas(size, scale, other)
		c.NoError(err)
		c.NotEqual(first, s.surface)
		c.Equal(other, s.raster.Props())
	})
}

// TestWindowSurfaceProps verifies that a window's surface is created with the session's subpixel layout and
// correction, which the environment does not replace in a headless session, and that SetTextGamma and
// SetTextPixelGeometry, and their undoing, reach a window that has already drawn.
func TestWindowSurfaceProps(t *testing.T) {
	c := check.New(t)
	t.Setenv(TextGammaEnvKey, "2.2,1")
	t.Setenv(TextPixelGeometryEnvKey, "VBGR")
	defer func() {
		textGammaOverride.Store(nil)
		textPixelGeometry.Store(0)
	}()
	screen := startHeadlessTest(t, HeadlessConfig{Width: 200, Height: 100})
	var w *Window
	c.True(screen.Do(func() { w = newHeadlessTestWindow(t, "props", geom.NewRect(0, 0, 100, 50)) }))
	props := func() canvassurface.Props {
		var p canvassurface.Props
		c.True(screen.Do(func() {
			p = w.surface.props
			c.Equal(p, w.surface.raster.Props(), "the props the canvas surface was created with")
		}))
		return p
	}
	session := canvassurface.Props{
		PixelGeometry: PixelGeometryRGBH,
		TextGamma:     font.NewTextGamma(headlessTextGamma, headlessTextContrast, 1),
	}
	c.Equal(session, props())

	c.True(screen.Do(func() { SetTextGamma(1.8, 0.25) }))
	c.Equal(font.NewTextGamma(1.8, 0.25, 1), props().TextGamma)
	c.True(screen.Do(func() { SetTextPixelGeometry(PixelGeometryBGRH) }))
	c.Equal(PixelGeometryBGRH, props().PixelGeometry)

	c.True(screen.Do(func() {
		ResetTextGamma()
		ResetTextPixelGeometry()
	}))
	c.Equal(session, props())
}

// TestTransparentWindowSurfaceProps verifies that a transparent window is given the session's correction but no subpixel
// layout, not even one that has been set.
func TestTransparentWindowSurfaceProps(t *testing.T) {
	c := check.New(t)
	defer textPixelGeometry.Store(0)
	screen := startHeadlessTest(t, HeadlessConfig{Width: 200, Height: 100})
	c.True(screen.Do(func() {
		w, err := NewWindow("transparent", TransparentWindowOption())
		c.NoError(err)
		want := canvassurface.Props{
			PixelGeometry: PixelGeometryUnknown,
			TextGamma:     font.NewTextGamma(headlessTextGamma, headlessTextContrast, 1),
		}
		c.Equal(want, w.surfaceProps())
		SetTextPixelGeometry(PixelGeometryBGRH)
		c.Equal(want, w.surfaceProps())
	}))
}
