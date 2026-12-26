package main

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestMakeTemplateTrayIcon(t *testing.T) {
	data := makeTemplateTrayIcon()
	if len(data) == 0 {
		t.Fatal("makeTemplateTrayIcon returned empty PNG bytes")
	}

	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() != 36 || bounds.Dy() != 36 {
		t.Fatalf("unexpected icon dimensions: got %dx%d, want 36x36", bounds.Dx(), bounds.Dy())
	}

	nrgba, ok := decoded.(*image.NRGBA)
	if !ok {
		t.Fatalf("unexpected image type %T, want *image.NRGBA", decoded)
	}

	// Verify pure monochrome template black and exact horizontal symmetry.
	for y := 0; y < 36; y++ {
		for x := 0; x < 36; x++ {
			c := nrgba.NRGBAAt(x, y)
			if c.A > 0 && (c.R != 0 || c.G != 0 || c.B != 0) {
				t.Fatalf("pixel (%d,%d) is not pure template black: %+v", x, y, c)
			}
			mirror := nrgba.NRGBAAt(35-x, y)
			if c != mirror {
				t.Fatalf("horizontal asymmetry at (%d,%d): got %+v vs mirror (%d,%d) %+v", x, y, c, 35-x, y, mirror)
			}
		}
	}

	// Verify 2px outer optical margin.
	for y := 0; y < 36; y++ {
		for x := 0; x < 36; x++ {
			if x <= 1 || x >= 34 || y <= 1 || y >= 34 {
				if a := nrgba.NRGBAAt(x, y).A; a != 0 {
					t.Fatalf("expected transparent 2px margin at (%d,%d), got alpha %d", x, y, a)
				}
			}
		}
	}

	// Verify squircle corner shoulders are opaque.
	for _, pt := range []image.Point{{5, 5}, {30, 30}} {
		if a := nrgba.NRGBAAt(pt.X, pt.Y).A; a != 255 {
			t.Fatalf("expected opaque squircle shoulder at %v, got alpha %d", pt, a)
		}
	}

	// Verify recessed dial background and inter-bar gaps are transparent.
	for _, pt := range []image.Point{{18, 6}, {18, 11}, {18, 29}, {11, 20}, {15, 20}} {
		if a := nrgba.NRGBAAt(pt.X, pt.Y).A; a != 0 {
			t.Fatalf("expected transparent dial background at %v, got alpha %d", pt, a)
		}
	}

	// Verify 12 o'clock indicator pip is opaque.
	for _, pt := range []image.Point{{17, 8}, {18, 8}, {17, 9}, {18, 9}} {
		if a := nrgba.NRGBAAt(pt.X, pt.Y).A; a < 200 {
			t.Fatalf("expected opaque 12 o'clock pip at %v, got alpha %d", pt, a)
		}
	}

	// Verify 5 waveform bars are opaque at mid-height.
	for _, x := range []int{9, 13, 17, 21, 25} {
		if a := nrgba.NRGBAAt(x, 20).A; a != 255 {
			t.Fatalf("expected opaque waveform bar at (%d,20), got alpha %d", x, a)
		}
	}

	// Verify strict height hierarchy: y=14 (center only), y=16 (center & inner), y=18 (all 5).
	wantRow14 := map[int]uint8{9: 0, 13: 0, 17: 255, 21: 0, 25: 0}
	for x, wantA := range wantRow14 {
		if gotA := nrgba.NRGBAAt(x, 14).A; gotA != wantA {
			t.Fatalf("row y=14 bar x=%d: got alpha %d, want %d", x, gotA, wantA)
		}
	}
	wantRow16 := map[int]uint8{9: 0, 13: 255, 17: 255, 21: 255, 25: 0}
	for x, wantA := range wantRow16 {
		if gotA := nrgba.NRGBAAt(x, 16).A; gotA != wantA {
			t.Fatalf("row y=16 bar x=%d: got alpha %d, want %d", x, gotA, wantA)
		}
	}
	for _, x := range []int{9, 13, 17, 21, 25} {
		if gotA := nrgba.NRGBAAt(x, 18).A; gotA != 255 {
			t.Fatalf("row y=18 bar x=%d: got alpha %d, want 255", x, gotA)
		}
	}
}
