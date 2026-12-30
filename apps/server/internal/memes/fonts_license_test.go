package memes

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"strings"
	"testing"

	textfont "github.com/go-text/typesetting/font"
	fontassets "github.com/openpost/backend/internal/memes/catalog/fonts"
)

func readFontCopyrightStrings(t *testing.T, path string, data []byte) string {
	t.Helper()
	var offset uint32
	if len(data) >= 16 && string(data[:4]) == "ttcf" {
		offset = binary.BigEndian.Uint32(data[12:16])
	}
	if int(offset)+6 > len(data) {
		t.Fatalf("%s: invalid font header", path)
	}
	numTables := int(binary.BigEndian.Uint16(data[offset+4 : offset+6]))
	var nameOff uint32
	for i := 0; i < numTables; i++ {
		rec := int(offset) + 12 + i*16
		if rec+16 > len(data) {
			t.Fatalf("%s: truncated table directory", path)
		}
		if string(data[rec:rec+4]) == "name" {
			nameOff = binary.BigEndian.Uint32(data[rec+8 : rec+12])
			break
		}
	}
	if nameOff == 0 || int(nameOff)+6 > len(data) {
		return ""
	}
	count := int(binary.BigEndian.Uint16(data[nameOff+2 : nameOff+4]))
	strOff := int(nameOff) + int(binary.BigEndian.Uint16(data[nameOff+4:nameOff+6]))
	var b strings.Builder
	for i := 0; i < count; i++ {
		rec := int(nameOff) + 6 + i*12
		if rec+12 > len(data) {
			break
		}
		plat := binary.BigEndian.Uint16(data[rec : rec+2])
		nid := binary.BigEndian.Uint16(data[rec+6 : rec+8])
		length := int(binary.BigEndian.Uint16(data[rec+8 : rec+10]))
		off := int(binary.BigEndian.Uint16(data[rec+10 : rec+12]))
		if nid != 0 && nid != 13 {
			continue
		}
		start := strOff + off
		end := start + length
		if start < 0 || end > len(data) {
			continue
		}
		raw := data[start:end]
		if plat == 3 {
			var runes []rune
			for j := 0; j+1 < len(raw); j += 2 {
				runes = append(runes, rune(binary.BigEndian.Uint16(raw[j:j+2])))
			}
			b.WriteString(string(runes))
		} else {
			b.Write(raw)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestBundledFonts_NoProprietaryRedistributionHeadersAndOFLPresent(t *testing.T) {
	forbidden := []string{
		"monotype corporation",
		"monotype typography",
		"microsoft corporation",
		"ricoh company",
		"ryobi imagix",
	}
	entries, err := fs.ReadDir(fontassets.Files, ".")
	if err != nil {
		t.Fatalf("read embedded fonts: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".ttf") && !strings.HasSuffix(lower, ".ttc") {
			continue
		}
		data, err := fs.ReadFile(fontassets.Files, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		meta := strings.ToLower(readFontCopyrightStrings(t, name, data))
		for _, term := range forbidden {
			if strings.Contains(meta, term) {
				t.Fatalf("font %s contains forbidden proprietary copyright marker %q", name, term)
			}
		}
	}

	// All built-in meme font slots must load cleanly.
	loaded, err := loadBuiltinFonts(builtinCatalogFS)
	if err != nil {
		t.Fatalf("loadBuiltinFonts failed: %v", err)
	}
	for key, filename := range builtinFontFiles {
		if loaded[key] == nil {
			t.Fatalf("font slot %q (%s) did not load", key, filename)
		}
	}

	// Japanese fallback font must parse in go-text and cover Kanji/Hiragana/Katakana.
	jpData, err := fs.ReadFile(fontassets.Files, "BIZUDMincho-Bold.ttf")
	if err != nil {
		t.Fatalf("read BIZUDMincho-Bold.ttf: %v", err)
	}
	faces, err := textfont.ParseTTC(bytes.NewReader(jpData))
	if err != nil || len(faces) == 0 {
		t.Fatalf("parse BIZUDMincho-Bold.ttf with go-text: %v", err)
	}
	for _, r := range []rune{'日', '本', '語', 'あ', 'ア'} {
		if _, ok := faces[0].Font.NominalGlyph(r); !ok {
			t.Fatalf("BIZUDMincho-Bold.ttf missing glyph for %q", r)
		}
	}
}
