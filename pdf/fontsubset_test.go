// Copyright (c) 2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package pdf

import (
	"bytes"
	"encoding/binary"
	"os"
	"slices"
	"testing"

	"github.com/richardwilkes/canvas/canvas"
	"github.com/richardwilkes/canvas/font"
)

// useGlyphs marks gids, and glyph 0 as every font resource does, as used.
func useGlyphs(gids ...uint16) *glyphUse {
	used := newGlyphUse(1, 0xFFFF)
	used.set(0)
	for _, gid := range gids {
		used.set(gid)
	}
	return &used
}

func glyphsOf(tables map[string][]byte) (g glyphTable, count int) {
	long := binary.BigEndian.Uint16(tables["head"][headLocaFormatOffset:]) != 0
	return glyphTable{loca: tables["loca"], glyf: tables["glyf"], long: long},
		int(binary.BigEndian.Uint16(tables["maxp"][maxpNumGlyphsOffset:]))
}

// horMetric is a glyph's advance and left side bearing.
func horMetric(tables map[string][]byte, gid int) (advance, bearing uint16) {
	full := int(binary.BigEndian.Uint16(tables["hhea"][hheaNumMetricsOffset:]))
	hmtx := tables["hmtx"]
	if gid < full {
		return binary.BigEndian.Uint16(hmtx[4*gid:]), binary.BigEndian.Uint16(hmtx[4*gid+2:])
	}
	return binary.BigEndian.Uint16(hmtx[4*(full-1):]), binary.BigEndian.Uint16(hmtx[4*full+2*(gid-full):])
}

// TestSubsetKeepsUsedGlyphs cuts each test font down to a few glyphs, and compares every kept glyph's outline and
// metrics, the glyphs a composite is made of among them, with the original's. The others are empty.
func TestSubsetKeepsUsedGlyphs(t *testing.T) {
	composites := 0
	for _, name := range []string{"Roboto-Regular.ttf", "DejaVuSans.subset.ttf", "colr.ttf"} {
		raw, err := os.ReadFile("../font/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		before := sfntTables(raw)
		from, count := glyphsOf(before)
		for gid := range count {
			program := subsetFontProgram(raw, useGlyphs(uint16(gid)))
			if len(program) >= len(raw) {
				t.Fatalf("%s: glyph %d alone takes %d bytes of %d", name, gid, len(program), len(raw))
			}
			checkSfnt(t, program)
			after := sfntTables(program)
			to, kept := glyphsOf(after)
			want, ok := from.closure(useGlyphs(uint16(gid)), count)
			if !ok || kept != len(want) {
				t.Fatalf("%s: glyph %d: %d glyphs, want %d", name, gid, kept, len(want))
			}
			outline, _ := from.outline(gid)
			if parts, _ := components(outline); len(parts) > 0 {
				composites++
				for _, part := range parts {
					if !want[part] {
						t.Errorf("%s: glyph %d is made of %d, which is not kept", name, gid, part)
					}
				}
			}
			for k := range kept {
				got, found := to.outline(k)
				if !found {
					t.Fatalf("%s: glyph %d cannot be read", name, k)
				}
				if !want[k] {
					if len(got) > 0 {
						t.Errorf("%s: unused glyph %d has an outline", name, k)
					}
					continue
				}
				outline, _ = from.outline(k)
				if !bytes.HasPrefix(got, outline) || len(got) > len(outline)+3 {
					t.Errorf("%s: glyph %d has another outline", name, k)
				}
				advance, bearing := horMetric(before, k)
				if a, b := horMetric(after, k); a != advance || b != bearing {
					t.Errorf("%s: glyph %d has metrics %d %d, want %d %d", name, k, a, b, advance, bearing)
				}
			}
			for _, tag := range []string{"cvt ", "fpgm", "prep", "gasp"} {
				if !bytes.Equal(before[tag], after[tag]) {
					t.Errorf("%s: the %s table differs", name, tag)
				}
			}
		}
	}
	if composites == 0 {
		t.Error("no test font has a composite glyph")
	}
}

// checkSfnt checks a font's checksums, its table order and its alignment.
func checkSfnt(t *testing.T, data []byte) {
	t.Helper()
	if sfntCheckSum(data) != fontCheckSumMagic {
		t.Error("the font's checksum is wrong")
	}
	var tags []string
	for i := range int(binary.BigEndian.Uint16(data[4:])) {
		record := data[sfntHeaderSize+i*sfntRecordSize:]
		tag := string(record[:4])
		tags = append(tags, tag)
		offset, length := binary.BigEndian.Uint32(record[8:]), binary.BigEndian.Uint32(record[12:])
		if offset%4 != 0 {
			t.Errorf("the %s table is not aligned", tag)
		}
		table := bytes.Clone(data[offset : offset+(length+3)&^3])
		if tag == "head" {
			binary.BigEndian.PutUint32(table[headAdjustmentOffset:], 0)
		}
		if sfntCheckSum(table) != binary.BigEndian.Uint32(record[4:]) {
			t.Errorf("the %s table's checksum is wrong", tag)
		}
	}
	if !slices.IsSorted(tags) {
		t.Errorf("the tables are not in order: %q", tags)
	}
}

// TestSubsetReadsBothLocaFormats cuts a font with outlines past what short offsets reach, and one whose used glyphs
// leave fewer than that.
func TestSubsetReadsBothLocaFormats(t *testing.T) {
	const count, size = 4, 60000
	head, maxp, hhea := make([]byte, headSize), make([]byte, 32), make([]byte, hheaSize)
	binary.BigEndian.PutUint16(head[headLocaFormatOffset:], 1)
	binary.BigEndian.PutUint16(maxp[maxpNumGlyphsOffset:], count)
	binary.BigEndian.PutUint16(hhea[hheaNumMetricsOffset:], 1) // one advance for all
	hmtx := []byte{2, 0, 0, 1, 0, 2, 0, 3, 0, 4}
	var loca, glyf []byte
	for gid := range count {
		loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
		glyf = append(glyf, 0, 1) // one contour
		glyf = append(glyf, bytes.Repeat([]byte{byte(gid + 1)}, size-2)...)
	}
	loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
	raw := buildSfnt(map[string][]byte{"head": head, "maxp": maxp, "hhea": hhea, "hmtx": hmtx, "loca": loca, "glyf": glyf})
	for _, c := range []struct {
		used  []uint16
		long  bool
		count int
	}{{[]uint16{2}, false, 3}, {[]uint16{1, 3}, true, 4}} {
		program := subsetFontProgram(raw, useGlyphs(c.used...))
		checkSfnt(t, program)
		tables := sfntTables(program)
		g, n := glyphsOf(tables)
		if g.long != c.long || n != c.count {
			t.Errorf("glyphs %v: long offsets %v and %d glyphs, want %v and %d", c.used, g.long, n, c.long, c.count)
		}
		for _, gid := range c.used {
			if data, ok := g.outline(int(gid)); !ok || len(data) != size || data[2] != byte(gid+1) {
				t.Errorf("glyphs %v: glyph %d has %d bytes", c.used, gid, len(data))
			}
			if advance, bearing := horMetric(tables, int(gid)); advance != 0x200 || bearing != gid+1 {
				t.Errorf("glyphs %v: glyph %d has metrics %#x %d", c.used, gid, advance, bearing)
			}
		}
	}
}

// TestSubsetLeavesWhatItCannotReadWhole covers data that is no TrueType font or a damaged one.
func TestSubsetLeavesWhatItCannotReadWhole(t *testing.T) {
	raw, err := os.ReadFile("../font/testdata/Roboto-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	damaged := func(tag string, change func(table []byte)) []byte {
		data := bytes.Clone(raw)
		change(sfntTables(data)[tag])
		return data
	}
	_, count := glyphsOf(sfntTables(raw))
	for name, data := range map[string][]byte{
		"empty":           {},
		"text":            []byte("no font at all, though long enough to have a header"),
		"cut short":       raw[:len(raw)/2],
		"header only":     raw[:sfntHeaderSize+3],
		"outlines beyond": damaged("loca", func(b []byte) { copy(b, bytes.Repeat([]byte{0xFF, 0}, 8)) }),
		"no glyphs":       damaged("maxp", func(b []byte) { b[4], b[5] = 0, 0 }),
		"no metrics":      damaged("hhea", func(b []byte) { b[34], b[35] = 0, 0 }),
	} {
		if got := subsetFontProgram(data, useGlyphs(40)); !bytes.Equal(got, data) {
			t.Errorf("%s: %d bytes became %d", name, len(data), len(got))
		}
	}
	// A used glyph the font does not have is left out.
	if got := subsetFontProgram(raw, useGlyphs(uint16(count))); len(got) >= len(raw) {
		t.Errorf("a glyph past the last one keeps all %d bytes", len(got))
	}
}

// TestTextEmbedsUsedGlyphsOnly checks that a document's font holds the glyphs of all its text, and little else.
func TestTextEmbedsUsedGlyphsOnly(t *testing.T) {
	tf := loadTestTypeface(t)
	f := font.NewFont(tf, 20, 1, 0)
	paint := canvas.NewPaint()
	data := renderPDF(t, 200, 100, func(c *canvas.Canvas) {
		c.DrawSimpleText([]byte("Hi"), font.TextEncodingUTF8, 10, 50, f, paint)
		c.DrawSimpleText([]byte("yo"), font.TextEncodingUTF8, 10, 80, f, paint)
	})
	validatePDF(t, data)
	whole, _ := tf.FontProgram()
	found := false
	for _, s := range allStreamContents(data) {
		tables := sfntTables([]byte(s))
		if tables == nil {
			continue
		}
		found = true
		if len(s) > len(whole)/4 {
			t.Errorf("four letters take %d bytes of the font's %d", len(s), len(whole))
		}
		g, _ := glyphsOf(tables)
		for _, r := range "Hiyo" {
			if outline, ok := g.outline(int(tf.UnicharToGlyph(r))); !ok || len(outline) == 0 {
				t.Errorf("%q has no outline", r)
			}
		}
	}
	if !found {
		t.Error("no font is embedded")
	}
}
