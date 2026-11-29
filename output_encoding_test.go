package main

import "testing"

func TestDecodeUnicodeAndChineseOutput(t *testing.T) {
	cases := []struct {
		name, encoding, want string
		bytes                []byte
	}{
		{"UTF-8", "", "中文", []byte("中文")},
		{"UTF-8 BOM", "", "中文", append([]byte{0xef, 0xbb, 0xbf}, []byte("中文")...)},
		{"UTF-16LE BOM", "", "中文", []byte{0xff, 0xfe, 0x2d, 0x4e, 0x87, 0x65}},
		{"UTF-16BE BOM", "", "中文", []byte{0xfe, 0xff, 0x4e, 0x2d, 0x65, 0x87}},
		{"CMD UTF-16LE", "", "中文\r\n", []byte{0x2d, 0x4e, 0x87, 0x65, 0x0d, 0, 0x0a, 0}},
		{"explicit UTF-16LE", "utf-16le", "中文", []byte{0x2d, 0x4e, 0x87, 0x65}},
		{"explicit UTF-16BE", "utf-16be", "中文", []byte{0x4e, 0x2d, 0x65, 0x87}},
		{"GBK", "gbk", "中文", []byte{0xd6, 0xd0, 0xce, 0xc4}},
		{"GB18030", "gb18030", "中文", []byte{0xd6, 0xd0, 0xce, 0xc4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodeOutput(tc.bytes, tc.encoding, "cmd"); got != tc.want {
				t.Errorf("decoded = %q, want %q", got, tc.want)
			}
		})
	}
}
