// Copyright (c) 2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Cutting a TrueType font program down to the glyphs a document draws. Glyph IDs are kept, since the CIDFont maps CIDs
// to them with the Identity map: an unused glyph becomes an empty one, and the glyphs after the last used one are left
// out. Only the tables a CIDFontType2 program needs are kept (ISO 32000-1 §9.9): the character map, names, layout and
// color tables of the original say nothing a PDF reader uses.

package pdf

import (
	"encoding/binary"
	"sort"
)

const (
	trueTypeVersion       = 0x00010000
	sfntHeaderSize        = 12
	sfntRecordSize        = 16
	headLocaFormatOffset  = 50
	headSize              = 54
	headAdjustmentOffset  = 8
	fontCheckSumMagic     = 0xB1B0AFBA
	maxpNumGlyphsOffset   = 4
	hheaNumMetricsOffset  = 34
	hheaSize              = 36
	compositeHeaderSize   = 10
	maxShortLocaOffset    = 2 * 0xFFFF
	compositeWordArgs     = 0x0001
	compositeScale        = 0x0008
	compositeMore         = 0x0020
	compositeXYScale      = 0x0040
	compositeTwoByTwo     = 0x0080
	longHorMetricSize     = 4
	leftSideBearingSize   = 2
	compositeRecordSize   = 4
	compositeByteArgsSize = 2
)

// subsetFontProgram returns program, a standalone TrueType font, holding only the used glyphs and the glyphs those are
// composed of. A font it cannot read as one is returned whole, which a PDF may embed just as well.
func subsetFontProgram(program []byte, used *glyphUse) []byte {
	tables := sfntTables(program)
	head, maxp, hhea, hmtx := tables["head"], tables["maxp"], tables["hhea"], tables["hmtx"]
	loca, glyf := tables["loca"], tables["glyf"]
	if len(head) < headSize || len(maxp) < maxpNumGlyphsOffset+2 || len(hhea) < hheaSize || len(loca) == 0 {
		return program
	}
	glyphs := glyphTable{loca: loca, glyf: glyf, long: binary.BigEndian.Uint16(head[headLocaFormatOffset:]) != 0}
	keep, ok := glyphs.closure(used, int(binary.BigEndian.Uint16(maxp[maxpNumGlyphsOffset:])))
	if !ok {
		return program
	}
	newHmtx, numMetrics, ok := subsetHorMetrics(hmtx, int(binary.BigEndian.Uint16(hhea[hheaNumMetricsOffset:])), keep)
	if !ok {
		return program
	}

	var newGlyf []byte
	offsets := make([]int, 0, len(keep)+1)
	for gid, kept := range keep {
		offsets = append(offsets, len(newGlyf))
		if kept {
			outline, _ := glyphs.outline(gid) // closure has read it
			newGlyf = append(newGlyf, outline...)
			for len(newGlyf)%4 != 0 {
				newGlyf = append(newGlyf, 0)
			}
		}
	}
	offsets = append(offsets, len(newGlyf))
	long := len(newGlyf) > maxShortLocaOffset
	var newLoca []byte
	for _, offset := range offsets {
		if long {
			newLoca = binary.BigEndian.AppendUint32(newLoca, uint32(offset))
		} else {
			newLoca = binary.BigEndian.AppendUint16(newLoca, uint16(offset/2))
		}
	}

	head, maxp, hhea = append([]byte(nil), head...), append([]byte(nil), maxp...), append([]byte(nil), hhea...)
	format := uint16(0)
	if long {
		format = 1
	}
	binary.BigEndian.PutUint16(head[headLocaFormatOffset:], format)
	binary.BigEndian.PutUint16(maxp[maxpNumGlyphsOffset:], uint16(len(keep)))
	binary.BigEndian.PutUint16(hhea[hheaNumMetricsOffset:], uint16(numMetrics))
	out := map[string][]byte{
		"head": head, "maxp": maxp, "hhea": hhea, "hmtx": newHmtx, "loca": newLoca, "glyf": newGlyf,
	}
	// What the glyphs' instructions run on, and at which sizes Windows applies them.
	for _, tag := range []string{"cvt ", "fpgm", "prep", "gasp"} {
		if table := tables[tag]; len(table) > 0 {
			out[tag] = table
		}
	}
	return buildSfnt(out)
}

// sfntTables returns a TrueType font's tables by tag, or nil for anything else and for a directory that reaches outside
// the data.
func sfntTables(data []byte) map[string][]byte {
	if len(data) < sfntHeaderSize {
		return nil
	}
	if version := binary.BigEndian.Uint32(data); version != trueTypeVersion && string(data[:4]) != "true" {
		return nil
	}
	count := int(binary.BigEndian.Uint16(data[4:]))
	if len(data) < sfntHeaderSize+count*sfntRecordSize {
		return nil
	}
	tables := make(map[string][]byte, count)
	for i := range count {
		record := data[sfntHeaderSize+i*sfntRecordSize:]
		offset, length := int(binary.BigEndian.Uint32(record[8:])), int(binary.BigEndian.Uint32(record[12:]))
		if offset+length > len(data) {
			return nil
		}
		tables[string(record[:4])] = data[offset : offset+length]
	}
	return tables
}

// glyphTable reads the outlines of a font's glyf table through its loca table.
type glyphTable struct {
	loca, glyf []byte
	long       bool
}

// outline returns a glyph's data, empty for a glyph with no outline. ok is false when the tables do not hold it.
func (g *glyphTable) outline(gid int) (data []byte, ok bool) {
	var from, to int
	if g.long {
		if len(g.loca) < 4*(gid+2) {
			return nil, false
		}
		from, to = int(binary.BigEndian.Uint32(g.loca[4*gid:])), int(binary.BigEndian.Uint32(g.loca[4*gid+4:]))
	} else {
		if len(g.loca) < 2*(gid+2) {
			return nil, false
		}
		from, to = 2*int(binary.BigEndian.Uint16(g.loca[2*gid:])), 2*int(binary.BigEndian.Uint16(g.loca[2*gid+2:]))
	}
	if from > to || to > len(g.glyf) {
		return nil, false
	}
	return g.glyf[from:to], true
}

// closure returns which glyphs a subset holds, up to the last of them: the used ones, those their outlines are composed
// of, and glyph 0, which every font must have. ok is false when an outline cannot be read.
func (g *glyphTable) closure(used *glyphUse, numGlyphs int) (keep []bool, ok bool) {
	if numGlyphs == 0 {
		return nil, false
	}
	keep = make([]bool, numGlyphs)
	keep[0] = true
	pending := []int{0}
	used.forEach(func(gid uint16) {
		if int(gid) < numGlyphs && !keep[gid] {
			keep[gid] = true
			pending = append(pending, int(gid))
		}
	})
	last := 0
	for len(pending) > 0 {
		gid := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		last = max(last, gid)
		data, found := g.outline(gid)
		if !found {
			return nil, false
		}
		parts, read := components(data)
		if !read {
			return nil, false
		}
		for _, part := range parts {
			if part >= numGlyphs {
				return nil, false
			}
			if !keep[part] {
				keep[part] = true
				pending = append(pending, part)
			}
		}
	}
	return keep[:last+1], true
}

// components returns the glyphs a composite glyph is made of, none for a simple one. ok is false for truncated data.
func components(glyph []byte) (gids []int, ok bool) {
	if len(glyph) == 0 {
		return nil, true
	}
	if len(glyph) < compositeHeaderSize {
		return nil, false
	}
	if int16(binary.BigEndian.Uint16(glyph)) >= 0 { // the number of contours
		return nil, true
	}
	for rest := glyph[compositeHeaderSize:]; ; {
		if len(rest) < compositeRecordSize {
			return nil, false
		}
		flags := binary.BigEndian.Uint16(rest)
		gids = append(gids, int(binary.BigEndian.Uint16(rest[2:])))
		if flags&compositeMore == 0 {
			return gids, true
		}
		size := compositeRecordSize + compositeByteArgsSize
		if flags&compositeWordArgs != 0 {
			size += 2
		}
		switch {
		case flags&compositeScale != 0:
			size += 2
		case flags&compositeXYScale != 0:
			size += 4
		case flags&compositeTwoByTwo != 0:
			size += 8
		}
		if len(rest) < size {
			return nil, false
		}
		rest = rest[size:]
	}
}

// subsetHorMetrics returns the hmtx table for the glyphs of keep, with nothing for those that are not kept, and how many
// full metrics it has. Glyphs past a font's full metrics have the advance of the last one, so that one always stays.
func subsetHorMetrics(hmtx []byte, numMetrics int, keep []bool) (table []byte, count int, ok bool) {
	if numMetrics == 0 {
		return nil, 0, false
	}
	count = min(numMetrics, len(keep))
	size := count * longHorMetricSize
	if len(keep) > numMetrics {
		size += (len(keep) - numMetrics) * leftSideBearingSize
	}
	if len(hmtx) < size {
		return nil, 0, false
	}
	table = make([]byte, size)
	for gid, kept := range keep {
		from, to := gid*longHorMetricSize, (gid+1)*longHorMetricSize
		if gid >= numMetrics {
			from = numMetrics*longHorMetricSize + (gid-numMetrics)*leftSideBearingSize
			to = from + leftSideBearingSize
		}
		if kept || gid == numMetrics-1 {
			copy(table[from:to], hmtx[from:to])
		}
	}
	return table, count, true
}

// buildSfnt assembles a TrueType font from its tables, with their checksums and the whole font's.
func buildSfnt(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for tag := range tables {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	selector := uint16(0)
	for 1<<(selector+1) <= len(tags) {
		selector++
	}
	searchRange := uint16(16) << selector
	out := binary.BigEndian.AppendUint32(nil, trueTypeVersion)
	out = binary.BigEndian.AppendUint16(out, uint16(len(tags)))
	out = binary.BigEndian.AppendUint16(out, searchRange)
	out = binary.BigEndian.AppendUint16(out, selector)
	out = binary.BigEndian.AppendUint16(out, uint16(len(tags)*sfntRecordSize)-searchRange)
	out = append(out, make([]byte, len(tags)*sfntRecordSize)...)
	adjustment := 0
	for i, tag := range tags {
		offset, length := len(out), len(tables[tag])
		out = append(out, tables[tag]...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		if tag == "head" {
			adjustment = offset + headAdjustmentOffset
			binary.BigEndian.PutUint32(out[adjustment:], 0)
		}
		record := out[sfntHeaderSize+i*sfntRecordSize:]
		copy(record, tag)
		binary.BigEndian.PutUint32(record[4:], sfntCheckSum(out[offset:]))
		binary.BigEndian.PutUint32(record[8:], uint32(offset))
		binary.BigEndian.PutUint32(record[12:], uint32(length))
	}
	binary.BigEndian.PutUint32(out[adjustment:], fontCheckSumMagic-sfntCheckSum(out))
	return out
}

// sfntCheckSum adds up data, a whole number of 32-bit words, as the sfnt format's checksums do.
func sfntCheckSum(data []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(data); i += 4 {
		sum += binary.BigEndian.Uint32(data[i:])
	}
	return sum
}
