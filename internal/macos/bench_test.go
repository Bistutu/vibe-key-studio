package macos

import "testing"

func BenchmarkParseShortcut(b *testing.B) {
	keys := []string{"cmd", "shift", "o"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ParseShortcut(keys); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseHoldKey(b *testing.B) {
	keys := []string{"right_opt"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ParseHoldKey(keys); err != nil {
			b.Fatal(err)
		}
	}
}
