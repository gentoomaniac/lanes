package api

import "regexp"

// Colours are stored as a short name (a palette name of web/src/board/colors.ts or any CSS colour
// name) or as #rrggbb, never as free text: board reads copy every label and card colour, so a
// long one would multiply. Migration 00039 holds the same shapes as CHECKs.
var (
	colorShape      = regexp.MustCompile(`^([a-z]{1,24}|#[0-9a-fA-F]{6})$`)
	backgroundShape = regexp.MustCompile(`^(color:#[0-9a-fA-F]{6}|gradient:[a-z]{1,24})$`)
)

func checkColor(field, value string) error {
	if !colorShape.MatchString(value) {
		return badRequest(field + " must be a colour name or #rrggbb")
	}
	return nil
}

func checkOptionalColor(field string, value *string) error {
	if value == nil {
		return nil
	}
	return checkColor(field, *value)
}

// checkBackground validates colour and gradient backgrounds; photos (image:<id>) are checked
// against the photo library by their callers.
func checkBackground(value string) error {
	if !backgroundShape.MatchString(value) {
		return badRequest("background must be color:#rrggbb, gradient:<name> or a photo of the library")
	}
	return nil
}
