package linkpreview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"

	xdraw "golang.org/x/image/draw"

	"github.com/gentoomaniac/lanes/pkg/safeimage"
)

const (
	// maxImageBytes is the download limit of an image.
	maxImageBytes = 5 << 20
	// maxImageSide and maxImagePixels are checked on the header, before the pixels are decoded.
	maxImageSide   = 4096
	maxImagePixels = 8_000_000

	// maxPhotoWidth is the width of a preview picture; maxIconSide the size of a favicon.
	maxPhotoWidth = 600
	maxIconSide   = 64
	jpegQuality   = 80
)

// Image is a downloaded picture, decoded and encoded again: JPEG for photos, PNG for icons.
type Image struct {
	Data        []byte
	ContentType string
}

var previewImageLimit = safeimage.DecodeLimits{MaxSide: maxImageSide, MaxPixels: maxImagePixels}

// reencode is reencodeNow in a decode slot of safeimage, under the deadline of ctx.
func reencode(ctx context.Context, data []byte, maxWidth, maxHeight int, asPNG bool) (Image, error) {
	return safeimage.Run(ctx, func() (Image, error) { return reencodeNow(data, maxWidth, maxHeight, asPNG) })
}

// reencodeNow decodes data and returns it scaled down to fit maxWidth by maxHeight pixels.
// Encoding afresh also strips metadata and whatever else the file carried.
func reencodeNow(data []byte, maxWidth, maxHeight int, asPNG bool) (Image, error) {
	source, err := safeimage.DecodeNow(data, previewImageLimit)
	if err != nil {
		return Image{}, err
	}
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width > maxWidth || height > maxHeight {
		scale := min(float64(maxWidth)/float64(width), float64(maxHeight)/float64(height))
		width, height = max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))
	}
	var out bytes.Buffer
	if asPNG {
		scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), source, bounds, xdraw.Over, nil)
		err = png.Encode(&out, scaled)
		return Image{Data: out.Bytes(), ContentType: "image/png"}, err
	}
	// JPEG has no transparency: put the picture on white.
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(scaled, scaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), source, bounds, xdraw.Over, nil)
	err = jpeg.Encode(&out, scaled, &jpeg.Options{Quality: jpegQuality})
	return Image{Data: out.Bytes(), ContentType: "image/jpeg"}, err
}
