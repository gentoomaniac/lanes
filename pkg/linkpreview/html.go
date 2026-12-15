package linkpreview

import (
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const (
	maxTitleRunes       = 200
	maxDescriptionRunes = 400
	maxSiteNameRunes    = 80
)

// pageMeta is what the head of a page says about itself. Image and Favicons are references as
// written in the page, possibly relative.
type pageMeta struct {
	Title, Description, SiteName, Image string
	Favicons                            []string
}

// parseHead reads the head of an HTML document: Open Graph tags first, then Twitter cards, then
// the plain title and description. It stops at the end of the head.
func parseHead(page io.Reader) pageMeta {
	tags := map[string]string{}
	var icons, touchIcons []string
	var title string
	tokenizer := html.NewTokenizer(page)
head:
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			break head
		case html.EndTagToken:
			if name, _ := tokenizer.TagName(); string(name) == "head" {
				break head
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			switch token.Data {
			case "body":
				break head
			case "title":
				if title == "" && tokenizer.Next() == html.TextToken {
					title = tokenizer.Token().Data
				}
			case "meta":
				key := strings.ToLower(attribute(token, "property"))
				if key == "" {
					key = strings.ToLower(attribute(token, "name"))
				}
				if _, seen := tags[key]; key != "" && !seen {
					tags[key] = attribute(token, "content")
				}
			case "link":
				rels := strings.Fields(strings.ToLower(attribute(token, "rel")))
				href := attribute(token, "href")
				switch {
				case href == "":
				case slices.Contains(rels, "apple-touch-icon"):
					touchIcons = append(touchIcons, href)
				case slices.Contains(rels, "icon"):
					icons = append(icons, href)
				}
			}
		}
	}
	return pageMeta{
		Title:       cleanText(firstNonEmpty(tags["og:title"], tags["twitter:title"], title), maxTitleRunes),
		Description: cleanText(firstNonEmpty(tags["og:description"], tags["twitter:description"], tags["description"]), maxDescriptionRunes),
		SiteName:    cleanText(tags["og:site_name"], maxSiteNameRunes),
		Image: strings.TrimSpace(firstNonEmpty(tags["og:image"], tags["og:image:url"], tags["og:image:secure_url"],
			tags["twitter:image"], tags["twitter:image:src"])),
		// Touch icons are PNG; a plain icon may be the .ico format, which cannot be re-encoded here.
		Favicons: append(touchIcons, icons...),
	}
}

func attribute(token html.Token, name string) string {
	for _, attr := range token.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// cleanText collapses whitespace, drops control characters and cuts the text to maxRunes.
func cleanText(text string, maxRunes int) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if runes := []rune(text); len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return text
}

// resolveReference makes a reference found in a page absolute against the page's address.
func resolveReference(base *url.URL, reference string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(reference))
	if err != nil {
		return "", false
	}
	resolved := base.ResolveReference(parsed)
	return resolved.String(), resolved.Scheme == "http" || resolved.Scheme == "https"
}
