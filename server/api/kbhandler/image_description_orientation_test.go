package kbhandler

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestRotateDescriptionImage(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			source.SetNRGBA(x, y, color.NRGBA{R: uint8(y*2 + x + 1), A: 255})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, source); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		degrees int
		rows    [][]uint8
	}{
		{0, [][]uint8{{1, 2}, {3, 4}, {5, 6}}},
		{90, [][]uint8{{5, 3, 1}, {6, 4, 2}}},
		{180, [][]uint8{{6, 5}, {4, 3}, {2, 1}}},
		{270, [][]uint8{{2, 4, 6}, {1, 3, 5}}},
	} {
		out, err := rotateDescriptionImage(data.Bytes(), tc.degrees)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds().Dx() != len(tc.rows[0]) || got.Bounds().Dy() != len(tc.rows) {
			t.Fatalf("rotation %d: wrong dimensions %v", tc.degrees, got.Bounds())
		}
		for y, row := range tc.rows {
			for x, want := range row {
				pixel := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
				if pixel.R != want {
					t.Errorf("rotation %d at (%d,%d): got %d want %d", tc.degrees, x, y, pixel.R, want)
				}
			}
		}
	}
	if _, err := rotateDescriptionImage(data.Bytes(), 45); err == nil {
		t.Error("accepted a non-right-angle rotation")
	}
	if _, err := rotateDescriptionImage([]byte("invalid image"), 90); err == nil {
		t.Error("accepted invalid raster data")
	}
}
