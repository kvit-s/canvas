// Copyright (c) 2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Live-context test for the textures a recording uploads for itself (see recordingrefs_test.go): once their creation refs
// are dropped, a later frame either finds the texture in the resource cache or, after a purge, uploads it again, and must
// look the same both ways. Skips when no GL context is available.

package gl_test

import (
	"bytes"
	"testing"

	"github.com/richardwilkes/canvas/canvas"
	"github.com/richardwilkes/canvas/colorcore"
	"github.com/richardwilkes/canvas/geom"
	"github.com/richardwilkes/canvas/gpu"
	"github.com/richardwilkes/canvas/gpu/gl"
	"github.com/richardwilkes/canvas/imagecore"
	"github.com/richardwilkes/canvas/path"
	"github.com/richardwilkes/canvas/patheffect"
	"github.com/richardwilkes/canvas/raster"
	"github.com/richardwilkes/canvas/shaders"
)

func TestLiveRecordedTexturesRedraw(t *testing.T) {
	_, dc := newLiveDirectContext(t)
	const w, h = 128, 128
	s := gl.MakeRenderTargetSurface(dc, gpu.ColorTypeRGBA8888, geom.ISize{Width: w, Height: h}, 1,
		gpu.MipmappedNo, gpu.OriginTopLeft, gpu.BudgetedYes, "recording-refs-live", nil)
	if s == nil {
		t.Fatal("MakeRenderTargetSurface returned nil")
	}

	const side = 16
	pixels := make([]byte, side*side*4)
	for i := range pixels {
		pixels[i] = 255
		if i%4 == 1 {
			pixels[i] = byte(i / 8)
		}
	}
	img := imagecore.NewRasterData(imagecore.MakeN32Premul(side, side), pixels, side*4)
	clip := path.New()
	clip.MoveTo(20, 20)
	clip.CubicTo(20, 60, 90, 60, 90, 20)
	clip.LineTo(50, 40)
	clip.Close()
	curve := path.New()
	curve.MoveTo(10, 90)
	curve.CubicTo(40, 60, 80, 150, 110, 90)
	line := path.New()
	line.MoveTo(10, 70)
	line.LineTo(110, 110)

	draw := func() []byte {
		c := s.Canvas()
		c.Clear(colorcore.RGB(255, 255, 255))
		c.Save()
		c.ClipPath(clip, raster.ClipIntersect, true)
		c.DrawPaint(canvas.NewPaint())
		c.Restore()
		paint := canvas.NewPaint()
		paint.AntiAlias = true
		paint.Style = canvas.StyleStroke
		paint.StrokeWidth = 1.5
		c.DrawPath(curve, paint)
		paint.PathEffect = patheffect.MakeDash([]float32{4, 3}, 0)
		c.DrawPath(line, paint)
		c.DrawImage(img, 100, 10, shaders.SamplingOptions{}, nil)
		// The image twice in one recording, so that the second draw shares the texture of the first.
		c.DrawImage(img, 100, 30, shaders.SamplingOptions{}, nil)
		buf := make([]byte, w*h*4)
		if !s.ReadPixels(rgba8888Premul(w, h), buf, w*4, 0, 0) {
			t.Fatal("ReadPixels failed")
		}
		return buf
	}

	first := draw()
	if !bytes.Contains(first, []byte{0, 0, 0, 255}) {
		t.Fatal("the first frame has no black pixel")
	}
	if !bytes.Equal(first, draw()) {
		t.Error("a frame that reuses the cached textures differs from the first")
	}
	dc.PurgeUnlockedResources(gpu.PurgeAllResources)
	if !bytes.Equal(first, draw()) {
		t.Error("a frame drawn after a purge differs from the first")
	}
}
