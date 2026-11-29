package main

import (
	"bytes"
	"slices"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	textunicode "golang.org/x/text/encoding/unicode"
)

func validOutputEncoding(encoding string) bool {
	return slices.Contains([]string{"", "utf-8", "gbk", "gb18030", "utf-16le", "utf-16be"}, encoding)
}

func decodeOutput(data []byte, encoding, shell string) string {
	switch encoding {
	case "utf-8":
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	case "gbk":
		data, _ = simplifiedchinese.GBK.NewDecoder().Bytes(data)
	case "gb18030":
		data, _ = simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	case "utf-16le", "utf-16be":
		order := textunicode.LittleEndian
		if encoding == "utf-16be" {
			order = textunicode.BigEndian
		}
		data, _ = textunicode.UTF16(order, textunicode.UseBOM).NewDecoder().Bytes(data)
	default:
		switch {
		case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
			data, _ = textunicode.UTF16(textunicode.LittleEndian, textunicode.UseBOM).NewDecoder().Bytes(data)
		case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
			data = data[3:]
		default:
			if order, ok := inferUTF16(data); ok {
				data, _ = textunicode.UTF16(order, textunicode.IgnoreBOM).NewDecoder().Bytes(data)
			} else if !utf8.Valid(data) {
				if text, ok := decodeLegacyOutput(data, shell); ok {
					return text
				}
			}
		}
	}
	return string(bytes.ToValidUTF8(data, []byte("�")))
}

func inferUTF16(data []byte) (textunicode.Endianness, bool) {
	// Windows CMD /U commonly omits the BOM. Look for ASCII code
	// units and line breaks at a consistent byte offset.
	var little, big int
	for i := 0; i+1 < len(data); i += 2 {
		a, b := data[i], data[i+1]
		if a > 0 && a < 128 && b == 0 {
			little++
		}
		if b > 0 && b < 128 && a == 0 {
			big++
		}
	}
	if little >= 2 && big == 0 {
		return textunicode.LittleEndian, true
	}
	if big >= 2 && little == 0 {
		return textunicode.BigEndian, true
	}
	return textunicode.LittleEndian, false
}
