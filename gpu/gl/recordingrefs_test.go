// Copyright (c) 2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Tests for the lifetime of the textures a recording uploads for itself: software coverage masks (path draws and clips)
// and image pixels. Each is made with a creation ref that has to be dropped once the recording is flushed; a texture that
// keeps it is never purgeable, so a window that draws a dashed line or a rounded clip grows by one texture per frame.

package gl

import (
	"testing"

	"github.com/richardwilkes/canvas/canvas"
	"github.com/richardwilkes/canvas/colorcore"
	"github.com/richardwilkes/canvas/geom"
	"github.com/richardwilkes/canvas/gpu"
	"github.com/richardwilkes/canvas/imagecore"
	"github.com/richardwilkes/canvas/path"
	"github.com/richardwilkes/canvas/patheffect"
	"github.com/richardwilkes/canvas/raster"
	"github.com/richardwilkes/canvas/shaders"
)

func recordingRefsStroke(width float32) *canvas.Paint {
	paint := canvas.NewPaint()
	paint.AntiAlias = true
	paint.Style = canvas.StyleStroke
	paint.StrokeWidth = width
	return paint
}

// recordingRefsCases draw something that needs an uploaded texture. All but the dashed line differ from frame to frame,
// as they do while a window scrolls.
var recordingRefsCases = []struct {
	draw func(c *canvas.Canvas, frame int)
	name string
	// uncached is true when the texture is of no use to a later frame, so none may be left once the frame is flushed.
	uncached bool
}{
	{
		name: "rounded-clip",
		draw: func(c *canvas.Canvas, frame int) {
			p := path.New()
			p.MoveTo(20, 20+float32(frame)*0.1)
			p.CubicTo(20, 60, 90, 60, 90, 20)
			p.LineTo(50, 40)
			p.Close()
			c.Save()
			c.ClipPath(p, raster.ClipIntersect, true)
			c.DrawPaint(canvas.NewPaint())
			c.Restore()
		},
	},
	{
		name:     "dashed-line",
		uncached: true,
		draw: func(c *canvas.Canvas, _ int) {
			paint := recordingRefsStroke(1.5)
			paint.PathEffect = patheffect.MakeDash([]float32{4, 3}, 0)
			p := path.New()
			p.MoveTo(10, 10)
			p.LineTo(110, 60)
			c.DrawPath(p, paint)
		},
	},
	{
		name: "curved-stroke",
		draw: func(c *canvas.Canvas, frame int) {
			p := path.New()
			p.MoveTo(10, 30+float32(frame)*0.1)
			p.CubicTo(40, 0, 80, 90, 110, 30)
			c.DrawPath(p, recordingRefsStroke(1.5))
		},
	},
	{
		name: "image",
		draw: func(c *canvas.Canvas, frame int) {
			const side = 8
			pixels := make([]byte, side*side*4)
			for i := range pixels {
				pixels[i] = 255
			}
			pixels[0] = byte(frame)
			info := imagecore.MakeN32Premul(side, side)
			c.DrawImage(imagecore.NewRasterData(info, pixels, side*4), 10, 10, shaders.SamplingOptions{}, nil)
		},
	},
}

// TestRecordedTexturesArePurgeable draws each case for many frames and checks that no texture but the destination's is
// still referenced afterwards.
func TestRecordedTexturesArePurgeable(t *testing.T) {
	const frames = 100
	for _, tc := range recordingRefsCases {
		t.Run(tc.name, func(t *testing.T) {
			dc := newFakeDirectContext(t)
			s := MakeRenderTargetSurface(dc, gpu.ColorTypeRGBA8888, geom.ISize{Width: 128, Height: 128}, 1,
				gpu.MipmappedNo, gpu.OriginTopLeft, gpu.BudgetedYes, "recording-refs", nil)
			if s == nil {
				t.Fatal("MakeRenderTargetSurface returned nil")
			}
			cache := dc.ResourceCache()
			frame := func(i int) {
				c := s.Canvas()
				c.Clear(colorcore.RGB(255, 255, 255))
				tc.draw(c, i)
				dc.FlushAndSubmit(false)
			}

			// The first frame also makes what every later one shares, such as the vertex buffers.
			frame(0)
			keyed := dc.ProxyProvider().NumUniqueKeyProxies()
			if keyed != 0 {
				t.Errorf("%d uniquely-keyed proxies outlived the flush, want 0", keyed)
			}
			first := cache.ResourceCount()
			dc.PurgeUnlockedResources(gpu.PurgeAllResources)
			held := cache.ResourceCount()
			for i := 1; i < frames; i++ {
				frame(i)
			}
			if got := cache.ResourceCount(); tc.uncached && got > first {
				t.Errorf("%d resources after %d frames, want at most the %d of the first", got, frames, first)
			}
			dc.PurgeUnlockedResources(gpu.PurgeAllResources)
			if got := cache.ResourceCount(); got > held {
				t.Errorf("%d resources cannot be purged after %d frames, want at most the %d of the first", got,
					frames, held)
			}
		})
	}
}
