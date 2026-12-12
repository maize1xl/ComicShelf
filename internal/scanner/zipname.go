package scanner

import (
	"archive/zip"
	"encoding/binary"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"hash/crc32"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

func resolved(f *zip.File, source, hint string) string {
	var enc encoding.Encoding
	switch hint {
	case "gb18030":
		enc = simplifiedchinese.GB18030
	case "big5":
		enc = traditionalchinese.Big5
	case "sjis":
		enc = japanese.ShiftJIS
	default:
		return zipImageName(f, source)
	}
	if f.Flags&(1<<11) != 0 || zipName(f) != f.Name {
		return zipName(f)
	}
	s, e := enc.NewDecoder().String(f.Name)
	if e != nil || strings.ContainsRune(s, utf8.RuneError) {
		return "\xff.jpg"
	}
	return s
}

// zipImageName only accepts legacy Big5 when a Han title in the archive
// basename corroborates it. Preserve separators and dot segments for validation.
func zipImageName(f *zip.File, source string) string {
	name := zipName(f)
	if utf8.ValidString(name) || f.Flags&(1<<11) != 0 || len(name) > 4096 {
		return name
	}
	decoded, err := traditionalchinese.Big5.NewDecoder().String(name)
	if err != nil || strings.ContainsRune(decoded, utf8.RuneError) {
		return name
	}
	original, err := traditionalchinese.Big5.NewEncoder().String(decoded)
	if err != nil || original != name {
		return name
	}
	base := path.Base(source)
	for _, word := range strings.FieldsFunc(decoded, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
		if utf8.RuneCountInString(word) >= 2 && strings.Contains(base, word) {
			return decoded
		}
	}
	return name
}

// zipName resolves the Info-ZIP Unicode Path field in the central directory.
// Its CRC covers the original filename bytes, before separator normalization.
// Keep the original ZIP member intact for reads. Callers validate the resolved path.
func zipName(f *zip.File) string {
	if f.Flags&(1<<11) != 0 {
		return f.Name
	}
	for extra := f.Extra; len(extra) >= 4; {
		id := binary.LittleEndian.Uint16(extra)
		size := int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if size > len(extra) {
			break
		}
		field := extra[:size]
		extra = extra[size:]
		if id != 0x7075 || len(field) <= 5 || field[0] != 1 {
			continue
		}
		if binary.LittleEndian.Uint32(field[1:5]) == crc32.ChecksumIEEE([]byte(f.Name)) && utf8.Valid(field[5:]) {
			return string(field[5:])
		}
	}
	return f.Name
}
