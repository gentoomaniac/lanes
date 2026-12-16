// Package safeimage decodes pictures that users or web sites supply: link previews and avatars
// both go through it. The type is sniffed, the header and for JPEG the scans are checked before
// anything is decoded, and decodes run in a few shared slots that stay taken until the work
// really ends, even when the caller gave up.
package safeimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"

	// Decoders that image.Decode needs for the accepted types.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"
)

const (
	// maxJPEGScans bounds the work of a progressive JPEG: every scan decodes the whole picture
	// again, so a small file with thousands of scans is a CPU bomb.
	maxJPEGScans = 16
	// maxDecodes bounds the decodes running at once, for previews and avatars together.
	maxDecodes = 2
)

// ErrNotAnImage means the data is not a PNG, JPEG, GIF or WebP picture, or its header does not
// say what it is. ErrImageTooLarge means the header names more pixels than the limits allow.
// ErrImageRefused means the file is a picture that is too expensive to decode (a JPEG with
// thousands of scans, for example).
var (
	ErrNotAnImage    = errors.New("not a PNG, JPEG, GIF or WebP image")
	ErrImageTooLarge = errors.New("image is too large")
	ErrImageRefused  = errors.New("image is too expensive to decode")
	decodeSlots      = make(chan struct{}, maxDecodes)
)

// DecodeLimits bound a picture, from its header, before anything is decoded.
type DecodeLimits struct {
	MaxSide, MaxPixels int
}

// Run runs work, which decodes pictures, under the deadline of ctx and the limit on
// parallel decodes; it gives up when either is exceeded. A decode cannot be stopped, so the
// goroutine keeps its slot until the work really ends, and abandoned work cannot pile up.
func Run[T any](ctx context.Context, work func() (T, error)) (T, error) {
	var none T
	select {
	case decodeSlots <- struct{}{}:
	case <-ctx.Done():
		return none, ctx.Err()
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-decodeSlots }()
		value, err := work()
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		return none, ctx.Err()
	}
}

// Decode checks data against the limits and decodes it, under the deadline of ctx and the
// shared limit on parallel decodes. It is the one way pictures that users or web sites supply
// are decoded: link previews and avatars both go through it.
func Decode(ctx context.Context, data []byte, limits DecodeLimits) (image.Image, error) {
	return Run(ctx, func() (image.Image, error) { return DecodeNow(data, limits) })
}

// DecodeNow sniffs the type (it is not taken from the server), checks the dimensions and,
// for JPEG, the scan count before the decoding allocates anything or spends time, and decodes.
func DecodeNow(data []byte, limits DecodeLimits) (image.Image, error) {
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return nil, ErrNotAnImage
	}
	if contentType == "image/jpeg" {
		if err := checkJPEG(data); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrImageRefused, err)
		}
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotAnImage, err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > limits.MaxSide || config.Height > limits.MaxSide ||
		config.Width*config.Height > limits.MaxPixels {
		return nil, fmt.Errorf("%w: %dx%d pixels", ErrImageTooLarge, config.Width, config.Height)
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	return picture, err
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
