package scene

import (
	"image"
	"image/color"
	"testing"
)

// Reading a cover without allocating per pixel must keep its colors, including those under alpha.
func TestCoverPixels(t *testing.T) {
	b := image.Rect(7, 3, 106, 80)
	photo := image.NewYCbCr(b, image.YCbCrSubsampleRatio420)
	art := image.NewNRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			photo.Y[photo.YOffset(x, y)] = uint8(5*x + y)
			i := photo.COffset(x, y)
			photo.Cb[i], photo.Cr[i] = uint8(x*11), uint8(y*7)
			art.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x * 413), G: uint16(y * 819), B: 65535, A: uint16((x % 4) * 21845)})
		}
	}
	for _, img := range []image.Image{photo, art} {
		// A wrapper exposing only At takes the general conversion path.
		plain := struct{ image.Image }{img}
		if got, want := CoverOf(img), CoverOf(plain); got != want {
			t.Errorf("%T: got %+v, want %+v", img, got, want)
		}
	}
}
