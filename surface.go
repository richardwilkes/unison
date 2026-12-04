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
	"os"
	"sync/atomic"

	"github.com/richardwilkes/canvas/canvas"
	"github.com/richardwilkes/canvas/font"
	canvasgeom "github.com/richardwilkes/canvas/geom"
	"github.com/richardwilkes/canvas/gpu"
	"github.com/richardwilkes/canvas/gpu/gl"
	"github.com/richardwilkes/canvas/raster"
	canvassurface "github.com/richardwilkes/canvas/surface"
	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/geom"
)

var opengl *gl.Interface

// PixelGeometry describes the arrangement of a display's color subpixels, which is what LCD subpixel anti-aliasing of
// text needs to know in order to place coverage on the right stripe.
type PixelGeometry = canvassurface.PixelGeometry

// The possible PixelGeometry values. Unknown turns LCD subpixel text off, leaving glyphs anti-aliased in grayscale.
const (
	PixelGeometryUnknown = canvassurface.PixelGeometryUnknown
	PixelGeometryRGBH    = canvassurface.PixelGeometryRGBH
	PixelGeometryBGRH    = canvassurface.PixelGeometryBGRH
	PixelGeometryRGBV    = canvassurface.PixelGeometryRGBV
	PixelGeometryBGRV    = canvassurface.PixelGeometryBGRV
)

// TextPixelGeometryEnvKey names the environment variable that replaces the subpixel layout the operating system
// reports. It takes the values Qt uses for the same purpose, RGB, BGR, VRGB and VBGR, and also NONE, which turns
// subpixel text off, leaving it anti-aliased in grayscale. The values are case-sensitive, and anything else is ignored.
// It only changes the default: SetTextPixelGeometry still has the last word. It is read whenever a window sets up its
// surface for text, so it replaces the layout of every display. A headless session does not consult it.
const TextPixelGeometryEnvKey = "UNISON_SUBPIXEL_AA_TYPE"

// textPixelGeometry holds what SetTextPixelGeometry was given, offset by one so that the zero value means it has not
// been called and the display is still to be asked.
var textPixelGeometry atomic.Int32

// textSettingsGeneration counts the changes to what text is drawn with that may concern every window: the overrides
// made through this package, and the platform's settings where it reports changes to them. A window resolves its
// surface props again once the count has moved on from the one it resolved them at.
var textSettingsGeneration atomic.Uint64

// TextPixelGeometry returns the subpixel layout text is rendered for by default. Unless SetTextPixelGeometry or,
// failing that, TextPixelGeometryEnvKey has said otherwise, that is whatever the platform's own text is set up for, so
// an application neither fringes text on a display its user has told the system is BGR nor sharpens it where the
// system has been told not to:
//
//   - Windows: the ClearType setting of the primary display. Horizontal RGB or BGR as the ClearType tuner left it, and
//     PixelGeometryUnknown when font smoothing is off or set to standard (grayscale) smoothing, or when the display is
//     rotated into portrait, where the stripes no longer run the way ClearType assumes. ClearType is set up for each
//     display, so a window on another display is rendered for that display's setting, worked out in the same way.
//   - Linux: the Xft/RGBA XSETTINGS value the desktop publishes, then the Xft.rgba X resource, which between them cover
//     GNOME, KDE, XFCE, Cinnamon, MATE and a hand-written ~/.Xresources. PixelGeometryUnknown when neither says
//     anything, which is also what Qt and GTK applications do on a desktop that has configured nothing.
//   - macOS: PixelGeometryUnknown. The system has drawn all of its own text in grayscale since 10.14 and does not say
//     what the panel's layout is.
//
// PixelGeometryUnknown means glyphs are anti-aliased in grayscale.
func TextPixelGeometry() PixelGeometry {
	if geometry, ok := textPixelGeometryOverride(activeHeadless() != nil); ok {
		return geometry
	}
	geometry, _ := apiTextPixelGeometry()
	return geometry
}

// textPixelGeometryOverride returns the subpixel layout SetTextPixelGeometry or, failing that, TextPixelGeometryEnvKey
// asks for, if either does. A headless session stands in for the display, so what the environment says about the real
// one is not consulted for it.
func textPixelGeometryOverride(headless bool) (geometry PixelGeometry, ok bool) {
	if v := textPixelGeometry.Load(); v != 0 {
		return PixelGeometry(v - 1), true
	}
	if headless {
		return PixelGeometryUnknown, false
	}
	return textPixelGeometryFromEnv()
}

// textPixelGeometryFromEnv returns the subpixel layout TextPixelGeometryEnvKey asks for, if it asks for one.
func textPixelGeometryFromEnv() (geometry PixelGeometry, ok bool) {
	switch os.Getenv(TextPixelGeometryEnvKey) {
	case "RGB":
		return PixelGeometryRGBH, true
	case "BGR":
		return PixelGeometryBGRH, true
	case "VRGB":
		return PixelGeometryRGBV, true
	case "VBGR":
		return PixelGeometryBGRV, true
	case "NONE":
		return PixelGeometryUnknown, true
	default:
		return PixelGeometryUnknown, false
	}
}

// SetTextPixelGeometry overrides the subpixel layout text is rendered for on every display, for a panel the operating
// system describes wrongly or not at all. PixelGeometryUnknown disables subpixel text altogether. It takes precedence
// over TextPixelGeometryEnvKey.
//
// Each window redraws with the new layout. Call this on the UI thread, or before Start.
func SetTextPixelGeometry(geometry PixelGeometry) {
	textPixelGeometry.Store(int32(geometry) + 1)
	textSettingsChanged()
}

// ResetTextPixelGeometry undoes SetTextPixelGeometry, going back to what the operating system reports. Like
// SetTextPixelGeometry, call it on the UI thread, or before Start.
func ResetTextPixelGeometry() {
	textPixelGeometry.Store(0)
	textSettingsChanged()
}

// textSettingsChanged has every window resolve its surface props again and redraw with them. It must be called on the
// UI thread, or before Start.
func textSettingsChanged() {
	textSettingsGeneration.Add(1)
	for _, w := range windowList {
		w.MarkForRedraw()
	}
}

// surfaceProps returns the props the window's surface is to be created with: the subpixel layout and the correction of
// the display it is on, or what has been set to replace them. A known pixel geometry is what lets the font stack
// promote a subpixel-anti-aliased font to a real LCD mask rather than quietly folding it back to grayscale. The props
// are kept until textSettingsChanged says they may have changed, or the platform clears surfacePropsGen for a window
// that has moved onto a display set up differently, so that drawing a frame asks the platform nothing.
func (w *Window) surfaceProps() canvassurface.Props {
	// Offset by one, so that a window's zero generation always means its props are still to be resolved.
	generation := textSettingsGeneration.Load() + 1
	if w.surfacePropsGen != generation {
		props, final := w.resolveSurfaceProps()
		w.lastSurfaceProps = props
		if final {
			w.surfacePropsGen = generation
		} else {
			// An answer that is not final is used as is and asked for again next time.
			w.surfacePropsGen = 0
		}
	}
	return w.lastSurfaceProps
}

// resolveSurfaceProps works out the window's surface props, and whether that answer is final. It is not final only
// while the operating system has yet to be asked, which is the case on Linux until Start has connected to the display.
// The overrides are applied here, when the surface is set up, so that one made at any time reaches every window. A
// transparent window has no subpixel layout whatever they say: the one alpha a pixel has cannot carry the separate
// coverage of its three stripes, which would leave colored fringes over whatever is behind the window.
func (w *Window) resolveSurfaceProps() (props canvassurface.Props, final bool) {
	geometry, gamma, contrast, final := w.apiTextSettings()
	headless := w.wnd.hw != nil
	if override, ok := textPixelGeometryOverride(headless); ok {
		geometry = override
		final = true
	}
	if w.transparent {
		geometry = PixelGeometryUnknown
	}
	gamma, contrast = resolveTextGamma(gamma, contrast, headless)
	return canvassurface.Props{
		PixelGeometry: geometry,
		TextGamma:     font.NewTextGamma(gamma, contrast, 1),
	}, final
}

type genericSurface interface {
	Canvas() *canvas.Canvas
}

type surface struct {
	context *gl.DirectContext
	surface genericSurface
	raster  *canvassurface.Surface // set instead of context when rendering on the CPU
	props   canvassurface.Props
	size    geom.Size
	scale   geom.Point
	cpuOnly bool // renders on the CPU even when cpuRenderingActive is false
}

// prepareCanvas returns a canvas drawing into the surface, creating the surface first if it has none yet or if its
// size, scale or props have changed.
func (s *surface) prepareCanvas(size geom.Size, scale geom.Point, props canvassurface.Props) (*Canvas, error) {
	if s.size != size || scale != s.scale || props != s.props {
		s.partialDispose()
		s.size = size
		s.scale = scale
		s.props = props
	}
	if s.surface == nil {
		pixelSize := canvasgeom.ISize{Width: int32(size.Width * scale.X), Height: int32(size.Height * scale.Y)}
		if !cpuRenderingActive && !s.cpuOnly && s.context == nil {
			if s.context = gl.MakeGLDirectContext(defaultOpenGL(), nil); s.context == nil {
				fallbackToCPURendering(errs.New("unable to create an OpenGL rendering context"))
			}
		}
		if s.context == nil {
			rs := canvassurface.NewRasterN32Premul(pixelSize.Width, pixelSize.Height, &s.props)
			if rs == nil {
				return nil, errs.New("unable to create CPU rendering surface")
			}
			s.raster = rs
			s.surface = rs
		} else if s.surface = gl.NewRenderTargetSurfaceFromBackendRenderTarget(s.context, gpu.ColorTypeRGBA8888,
			pixelSize, gl.FormatFromEnum(gl.RGBA8), 1, 8, 0, gpu.OriginBottomLeft, &s.props); s.surface == nil {
			return nil, errs.New("unable to create rendering surface")
		}
	}
	c := &Canvas{
		canvas:  s.surface.Canvas(),
		surface: s,
	}
	if s.context != nil {
		s.context.ResetContext(gl.AllBackendState)
	}
	c.RestoreToCount(1)
	c.SetMatrix(geom.NewScaleMatrix(scale.X, scale.Y))
	return c, nil
}

func (s *surface) flush(syncCPU bool) {
	if s != nil && s.surface != nil && s.context != nil {
		s.context.FlushAndSubmit(syncCPU)
	}
}

// rasterPixmap returns the pixel store backing this surface when rendering on the CPU, or nil when GPU-backed.
func (s *surface) rasterPixmap() *raster.Pixmap {
	if s.raster != nil {
		return s.raster.Pixmap()
	}
	return nil
}

func (s *surface) partialDispose() {
	s.surface = nil
	s.raster = nil
}

func (s *surface) dispose() {
	s.partialDispose()
	if s.context != nil {
		releaseImagesForContext(s.context)
		s.context.AbandonContext()
		s.context.Destroy()
		s.context = nil
	}
}

func defaultOpenGL() *gl.Interface {
	if opengl == nil {
		opengl = gl.MakeNativeInterface()
	}
	return opengl
}
