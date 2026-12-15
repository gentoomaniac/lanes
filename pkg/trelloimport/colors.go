package trelloimport

import (
	"strconv"
	"strings"
)

// laneColors are the label and cover colours the frontend palette knows (web/src/board/colors.ts).
var laneColors = map[string]bool{
	"green": true, "yellow": true, "orange": true, "red": true, "purple": true,
	"blue": true, "sky": true, "lime": true, "pink": true, "gray": true,
}

// mapColor maps a Trello label or cover colour to a Lanes one: the _dark and _light variants
// become the base colour, black and colourless become gray. The second result is false for
// names Lanes cannot place, which also become gray.
func mapColor(trelloColor string) (string, bool) {
	name := strings.TrimSuffix(strings.TrimSuffix(trelloColor, "_dark"), "_light")
	switch {
	case laneColors[name]:
		return name, true
	case name == "" || name == "black":
		return "gray", true
	default:
		return "gray", false
	}
}

// Board backgrounds are stored as "color:#rrggbb" or "gradient:<name>"; these are the presets of
// web/src/backgrounds.ts. Trello's named colour backgrounds are exactly the colour presets.
var (
	presetColors    = []string{"#0079bf", "#d29034", "#519839", "#b04632", "#89609e", "#cd5a91", "#4bbf6b", "#00aecc", "#838c91"}
	gradientAnchors = map[string]string{
		"ocean": "#0c66e4", "sunset": "#f5576c", "forest": "#1f845a",
		"berry": "#8e44ad", "night": "#1d2b64", "slate": "#485563",
	}
	defaultBackground  = "color:" + presetColors[0]
	defaultGradientKey = "ocean"
)

// mapBackground picks the preset nearest to the board's Trello background. A photo background
// becomes the gradient nearest to the photo's top colour; that is what the board keeps when the
// photo itself cannot be copied (Plan.BackgroundPhoto).
func mapBackground(export *Export) string {
	prefs := export.Prefs
	if export.BackgroundPhotoURL() != "" {
		gradient := defaultGradientKey
		if rgb, ok := parseHexColor(prefs.BackgroundTopColor); ok {
			gradient = nearest(rgb, gradientAnchors)
		}
		return "gradient:" + gradient
	}
	if rgb, ok := parseHexColor(prefs.BackgroundColor); ok {
		anchors := make(map[string]string, len(presetColors))
		for _, preset := range presetColors {
			anchors[preset] = preset
		}
		return "color:" + nearest(rgb, anchors)
	}
	return defaultBackground
}

// photoWidth is the width a board photo should have at least: a full-screen background.
const photoWidth = 1920

// BackgroundPhotoURL is the address of the board's photo background, or "" for a board without
// one: the smallest scaled image that is at least photoWidth wide, else the largest, else the
// unscaled image.
func (e *Export) BackgroundPhotoURL() string {
	best, bestWidth := "", 0
	for _, scaled := range e.Prefs.BackgroundImageScaled {
		var isBetter bool
		switch {
		case scaled.URL == "":
		case best == "":
			isBetter = true
		case bestWidth < photoWidth:
			isBetter = scaled.Width > bestWidth
		default:
			isBetter = scaled.Width >= photoWidth && scaled.Width < bestWidth
		}
		if isBetter {
			best, bestWidth = scaled.URL, scaled.Width
		}
	}
	if best == "" {
		return e.Prefs.BackgroundImage
	}
	return best
}

type rgb [3]int

func parseHexColor(hex string) (rgb, bool) {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return rgb{}, false
	}
	value, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return rgb{}, false
	}
	return rgb{int(value >> 16), int(value >> 8 & 0xff), int(value & 0xff)}, true
}

// nearest returns the key of the anchor colour closest to target (squared RGB distance); ties
// go to the alphabetically first key so that the result does not depend on map order.
func nearest(target rgb, anchors map[string]string) string {
	best, bestDistance := "", -1
	for key, hex := range anchors {
		anchor, _ := parseHexColor(hex)
		distance := 0
		for i := range target {
			distance += (target[i] - anchor[i]) * (target[i] - anchor[i])
		}
		if bestDistance < 0 || distance < bestDistance || (distance == bestDistance && key < best) {
			best, bestDistance = key, distance
		}
	}
	return best
}
