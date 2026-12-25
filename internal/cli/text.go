package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Everything in an email is written by a stranger. Escape sequences in it could change the
// terminal (its title, the clipboard, what is on screen) and bidi marks can disguise a link.
func hidden(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\u200e' || r == '\u200f' ||
		r == '\u061c' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

// cleanText makes text of an email safe to print, and keeps its lines.
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && hidden(r) {
			return -1
		}
		return r
	}, s)
}

// cleanLine is cleanText on one line.
func cleanLine(s string) string {
	return strings.Join(strings.Fields(cleanText(s)), " ")
}

// cleanJSON indents JSON (unless compact) and writes characters a terminal obeys as \u escapes.
func cleanJSON(raw []byte, compact bool) string {
	var out bytes.Buffer
	if compact {
		if json.Compact(&out, raw) != nil {
			return ""
		}
	} else if json.Indent(&out, raw, "", "  ") != nil {
		return ""
	}
	var b strings.Builder
	for _, r := range out.String() {
		if r != '\n' && hidden(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func shorten(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	return string([]rune(s)[:width-1]) + "…"
}

var (
	htmlDrop   = regexp.MustCompile(`(?is)<!--.*?-->|<(?:script|style|head|title)\b.*?</(?:script|style|head|title)\s*>`)
	htmlLink   = regexp.MustCompile(`(?is)<a\b[^>]*?\bhref\s*=\s*(?:"([^"]*)"|'([^']*)')[^>]*>(.*?)</a\s*>`)
	htmlBreak  = regexp.MustCompile(`(?i)<(?:br|/p|/div|/tr|/li|/h[1-6]|/table)\b[^>]*>`)
	htmlTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlSpace  = regexp.MustCompile(`[ \t\r\f\x{a0}]+`)
	blankLines = regexp.MustCompile(`\n\s*\n\s*\n+`)
)

// htmlText is a readable text version of an email that has only HTML. Links keep their address.
func htmlText(s string) string {
	s = htmlDrop.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = htmlLink.ReplaceAllStringFunc(s, func(link string) string {
		m := htmlLink.FindStringSubmatch(link)
		return m[3] + " &lt;" + m[1] + m[2] + "&gt; "
	})
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = html.UnescapeString(htmlTag.ReplaceAllString(s, ""))
	lines := strings.Split(htmlSpace.ReplaceAllString(s, " "), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

var reservedName = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\.|$)`)

// safeFilename turns an attachment's name into a plain file name on every system.
func safeFilename(name string) string {
	name = cleanLine(name)
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	for len(name) > 150 {
		_, size := utf8.DecodeRuneInString(name)
		name = name[size:]
	}
	name = strings.Trim(name, ". ")
	if name == "" {
		return "attachment"
	}
	if reservedName.MatchString(name) {
		return "_" + name
	}
	return name
}
