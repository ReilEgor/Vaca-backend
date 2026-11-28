// Package sections splits a vacancy text into the description, the requirements and the company part.
package sections

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

const (
	// maxHeading is the longest line ending with a colon that is still read as a heading.
	maxHeading = 60
	// maxBareWords is the longest unmarked line, such as "Requirements", read as a known heading.
	maxBareWords = 3
	// maxTitleWords is the longest requirements title of a plain text, which has no markup to rely on.
	maxTitleWords = 6
)

// Companies format their texts freely, so a heading is either a real h-tag (strong) or a bold or
// colon-terminated line (weak).
type level int

const (
	plain level = iota
	weak
	strong
)

type block struct {
	text  string
	level level
}

type collector struct {
	out        []block
	line       strings.Builder
	plainText  bool // the current line has text outside bold tags
	inBold     int
	listPrefix string
}

func (c *collector) flush(heading level) {
	line := strings.Join(strings.Fields(c.line.String()), " ")
	c.line.Reset()
	bold := !c.plainText
	c.plainText = false
	if line == "" {
		return
	}
	prefix := c.listPrefix
	c.listPrefix = ""
	short := utf8.RuneCountInString(line) <= maxHeading
	if heading == plain && prefix == "" && short && (bold || strings.HasSuffix(line, ":") || isBareHeading(line)) {
		heading = weak
	}
	c.out = append(c.out, block{text: prefix + line, level: heading})
}

// isBareHeading recognizes a known heading written as an ordinary line.
func isBareHeading(line string) bool {
	return len(strings.Fields(line)) <= maxBareWords && !strings.ContainsAny(line, ".,;!?") &&
		classify(line) != description
}

// isRequirementsTitle recognizes titles such as "What we're looking for". Only the requirements are
// searched this way: the words naming a company section are common in ordinary list items.
func isRequirementsTitle(line string) bool {
	words, first := 0, rune(0)
	for _, word := range strings.Fields(line) {
		if i := strings.IndexFunc(word, unicode.IsLetter); i >= 0 {
			if words == 0 {
				first, _ = utf8.DecodeRuneInString(word[i:])
			}
			words++
		}
	}
	return words <= maxTitleWords && utf8.RuneCountInString(line) <= maxHeading && unicode.IsUpper(first) &&
		!strings.ContainsAny(line, ".,;!?") && classify(line) == requirements
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func (c *collector) walk(n *html.Node) {
	if n.Type == html.TextNode {
		c.line.WriteString(n.Data)
		// Emoji and punctuation around a bold heading do not make it ordinary text.
		if c.inBold == 0 && strings.IndexFunc(n.Data, isWordRune) >= 0 {
			c.plainText = true
		}
		return
	}
	if n.Type == html.ElementNode {
		c.element(n)
	}
}

func (c *collector) element(n *html.Node) {
	heading := plain
	isBlock := false
	switch n.Data {
	case "script", "style":
		return
	case "br":
		c.flush(plain)
		return
	case "b", "strong":
		c.inBold++
		defer func() { c.inBold-- }()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		heading, isBlock = strong, true
	case "li":
		isBlock = true
		c.flush(plain)
		c.listPrefix = "• "
	case "p", "div", "ul", "ol", "table", "tr":
		isBlock = true
	}
	if isBlock && n.Data != "li" {
		c.flush(plain)
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		c.walk(child)
	}
	if isBlock {
		c.flush(heading)
		if n.Data == "li" {
			c.listPrefix = ""
		}
	}
}

// Split separates the sections of a vacancy written in HTML.
func Split(s *goquery.Selection) (desc, reqs, company string) {
	c := &collector{}
	for _, n := range s.Nodes {
		c.walk(n)
		c.flush(plain)
	}
	return splitSections(c.out)
}

// SplitText separates the sections of a vacancy written as plain text, one paragraph or list item a line.
func SplitText(text string) (desc, reqs, company string) {
	c := &collector{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		// A list item is never a heading, however short.
		if strings.IndexAny(line, "-•–—*·") == 0 {
			c.listPrefix, line = "• ", strings.TrimLeft(line, "-•–—*· \t")
		}
		heading := plain
		if c.listPrefix == "" && isRequirementsTitle(line) {
			heading = weak
		}
		c.line.WriteString(line)
		c.plainText = true
		c.flush(heading)
	}
	return splitSections(c.out)
}

type section int

const (
	description section = iota
	requirements
	about
)

var (
	requirementMarks = []string{
		"requirement", "qualification", "must have", "you bring", "required skills", "what we expect",
		"looking for", "your profile", "you need", "required experience", "great fit", "your skills",
		"expectations", "you’ll bring", "you'll bring", "good fit", "few musts",
		"вимоги", "очікуємо", "очікуван", "необхідні", "що потрібно", "шукаємо", "для нас важливо",
		"важливо для", "знадобляться", "ти маєш",
	}
	aboutMarks = []string{
		"about us", "about the company", "about company", "who we are", "we offer", "benefits", "perks",
		"will love", "you will get", "you’ll get", "you'll get", "our value", "why join",
		"what you get", "про нас", "про компанію", "пропонуємо", "пропонує", "умови", "переваги",
	}
)

func classify(heading string) section {
	h := strings.ToLower(heading)
	matches := func(mark string) bool { return strings.Contains(h, mark) }
	switch {
	// "Who we are looking for" describes the candidate, not the company.
	case strings.Contains(h, "who we are looking for"):
		return requirements
	case slices.ContainsFunc(aboutMarks, matches):
		return about
	case slices.ContainsFunc(requirementMarks, matches):
		return requirements
	default:
		return description
	}
}

// splitSections moves the requirement and company parts out of the description. A section opened by
// a real heading is not closed by a bold sub-heading inside it.
func splitSections(lines []block) (desc, reqs, company string) {
	var parts [3][]string
	current, opened := description, plain
	for _, b := range lines {
		if b.level != plain {
			next := classify(b.text)
			switch {
			case next != description:
				current, opened = next, b.level
				continue // the heading of an extracted section is not repeated in its text
			case b.level >= opened:
				current, opened = description, plain
			}
		}
		parts[current] = append(parts[current], b.text)
	}
	return strings.Join(parts[description], "\n"), strings.Join(parts[requirements], "\n"),
		strings.Join(parts[about], "\n")
}
