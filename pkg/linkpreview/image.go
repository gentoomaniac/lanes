package linkpreview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"

	// Decoders that image.Decode needs for the accepted types (PNG and JPEG are imported above).
	_ "image/gif"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// maxImageBytes is the download limit of an image.
	maxImageBytes = 5 << 20
	// maxImageSide and maxImagePixels are checked on the header, before the pixels are decoded.
	maxImageSide   = 4096
	maxImagePixels = 8_000_000
	// maxJPEGScans bounds the work of a progressive JPEG: every scan decodes the whole picture
	// again, so a small file with thousands of scans is a CPU bomb.
	maxJPEGScans = 16
	// maxDecodes bounds the decodes running at once. A decode cannot be stopped, so one that
	// overruns its deadline keeps its slot until it ends and cannot pile up with others.
	maxDecodes = 2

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

var errNotAnImage = errors.New("not a PNG, JPEG, GIF or WebP image")

var decodeSlots = make(chan struct{}, maxDecodes)

// reencode is reencodeNow under the deadline of ctx and the limit on parallel decodes; it gives
// up when either is exceeded, and the decode goroutine ends by itself.
func reencode(ctx context.Context, data []byte, maxWidth, maxHeight int, asPNG bool) (Image, error) {
	select {
	case decodeSlots <- struct{}{}:
	case <-ctx.Done():
		return Image{}, ctx.Err()
	}
	type result struct {
		image Image
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-decodeSlots }()
		image, err := reencodeNow(data, maxWidth, maxHeight, asPNG)
		done <- result{image, err}
	}()
	select {
	case r := <-done:
		return r.image, r.err
	case <-ctx.Done():
		return Image{}, ctx.Err()
	}
}

// reencodeNow decodes data and returns it scaled down to fit maxWidth by maxHeight pixels. The
// type is sniffed, not taken from the server, and the dimensions (and for JPEG the scan count)
// are checked before the decoding allocates anything or spends time. Encoding afresh also strips
// metadata and whatever else the file carried.
func reencodeNow(data []byte, maxWidth, maxHeight int, asPNG bool) (Image, error) {
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return Image{}, errNotAnImage
	}
	if http.DetectContentType(data) == "image/jpeg" {
		if err := checkJPEG(data); err != nil {
			return Image{}, err
		}
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Image{}, err
	}
	if config.Width < 1 || config.Height < 1 || config.Width > maxImageSide || config.Height > maxImageSide ||
		config.Width*config.Height > maxImagePixels {
		return Image{}, fmt.Errorf("image of %dx%d pixels is too large", config.Width, config.Height)
	}
	source, _, err := image.Decode(bytes.NewReader(data))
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

// checkJPEG walks the markers of a JPEG without decoding it and refuses files that are cheap to
// make and expensive to decode: more than maxJPEGScans scans, more than four components or a
// sampling factor above four.
func checkJPEG(data []byte) error {
	scans := 0
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			i++
			continue
		}
		marker := data[i+1]
		switch {
		case marker == 0xFF:
			i++ // fill byte
			continue
		case marker == 0x00 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01:
			i += 2 // not a segment with a length
			continue
		case marker == 0xD9:
			return nil
		}
		length := int(data[i+2])<<8 | int(data[i+3])
		segment := data[i+2 : min(i+2+length, len(data))]
		switch {
		case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC: // start of frame
			if err := checkJPEGFrame(segment); err != nil {
				return err
			}
		case marker == 0xDA: // start of scan: the entropy-coded data follows the header
			if scans++; scans > maxJPEGScans {
				return fmt.Errorf("JPEG with more than %d scans", maxJPEGScans)
			}
		}
		i += 2 + length
	}
	return nil
}

func checkJPEGFrame(segment []byte) error {
	// length (2), precision (1), height (2), width (2), components (1), then 3 bytes per component.
	if len(segment) < 8 {
		return errors.New("truncated JPEG")
	}
	components := int(segment[7])
	if components < 1 || components > 4 || len(segment) < 8+3*components {
		return fmt.Errorf("JPEG with %d components", components)
	}
	for c := range components {
		sampling := segment[8+3*c+1]
		if h, v := sampling>>4, sampling&0x0F; h < 1 || h > 4 || v < 1 || v > 4 {
			return errors.New("JPEG with unusual sampling factors")
		}
	}
	return nil
}
