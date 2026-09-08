package main

import (
	"regexp"
	"strings"
)

// Markdown produced by xberg needs a few document-agnostic clean-up passes
// before it is usable:
//
//   - Running headers and footers. xberg only removes page furniture that
//     repeats verbatim in a page margin. Footers that carry a page number
//     ("… Seite 7/35") differ on every page, and the PDF extractor frequently
//     merges them into the last paragraph of a page, so they survive into the
//     output. The passes below detect the repeating word sequence itself and
//     therefore work regardless of the concrete wording.
//   - Bullet glyphs. Symbol-font bullets map to the Unicode private use area
//     and arrive as an unrenderable paragraph in front of the item text.
//   - Cover page headings. Font-size clustering promotes every large glyph run
//     on a title page to a heading, which invents headings that the source
//     document does not have.
//   - Uniform bold. Some embedded font subsets advertise a bold weight for the
//     whole document, which makes the extractor wrap every paragraph in "**".
const (
	// Longest running header/footer that is searched for, in tokens.
	maxFurnitureTokens = 12
	// Shortest normalized header/footer that may be removed, in characters.
	// Guards against deleting stray punctuation that ends most pages.
	minFurnitureLength = 4
	// Furniture detection needs enough pages to tell repetition from content.
	minFurniturePages = 4
	// A cover page carries at most this many words; anything longer is a
	// regular content page whose headings must be left alone.
	maxCoverPageWords = 120
	// Uniform-bold detection needs a reasonable amount of text to be reliable.
	minUniformBoldChars = 500
	// Share of body text that must be bold before bold is treated as noise.
	minUniformBoldRatio = 0.9
	// Longest line that may be discarded as leftover emphasis markers.
	maxMarkupOnlyLine = 6
)

// nonWordRun matches the punctuation, whitespace and emphasis markers that may
// separate two words of a running header or footer.
const nonWordRun = `[^\p{L}\p{N}]*`

var (
	digitRunPattern      = regexp.MustCompile(`[0-9]+`)
	wordPattern          = regexp.MustCompile(`[\p{L}\p{N}]+`)
	letterPattern        = regexp.MustCompile(`\p{L}`)
	headingLinePattern   = regexp.MustCompile(`^(#{1,6})[ \t]+(.*?)[ \t]*$`)
	tableRowPattern      = regexp.MustCompile(`^[ \t]*\|`)
	listMarkerPattern    = regexp.MustCompile(`^(?:[-*+]|[0-9]+\.)[ \t]+`)
	imageOnlyLinePattern = regexp.MustCompile(`^[ \t]*!\[[^\]]*\]\([^)]*\)[ \t]*$`)
	markupOnlyPattern    = regexp.MustCompile(`^[ \t*_]*$`)
	trailingEmphasis     = regexp.MustCompile(`[ \t]+(\*+|_+)$`)
	blankRunPattern      = regexp.MustCompile(`\n{3,}`)
)

// postProcess turns raw xberg Markdown into the Markdown that is written to
// disk. pages holds the per-page rendering of the same document and is empty
// for formats without pagination, in which case the page-aware passes are
// skipped.
func postProcess(content string, pages []string) string {
	content = stripRunningFurniture(content, pages)
	content = restoreBulletLists(content)
	content = demoteCoverPageHeadings(content, pages)
	content = stripUniformBold(content)
	return tidyMarkdown(content)
}

// restoreBulletLists turns the bullet glyphs that PDF extraction leaves behind
// back into Markdown list items.
//
// Word writes the bullet of a list item as a glyph of a symbol font, which maps
// to the Unicode private use area and therefore cannot be rendered. The
// extractor emits it as a paragraph of its own, followed by the text of the
// item as a second paragraph. Second-level items use a literal "o" of the
// Courier New font and end up the same way. Both are folded back into one list
// item; nesting depth is not reconstructed, as the glyph does not carry it.
func restoreBulletLists(content string) string {
	blocks := strings.Split(content, "\n\n")
	result := make([]string, 0, len(blocks))
	for index := 0; index < len(blocks); index++ {
		if !isBulletMarker(blocks[index]) {
			result = append(result, stripPrivateUse(blocks[index]))
			continue
		}
		item, consumed := bulletListItem(blocks, index+1)
		if consumed == 0 {
			// A marker without an item behind it carries no information.
			continue
		}
		result = append(result, item)
		index += consumed
	}
	return strings.Join(result, "\n\n")
}

// isBulletMarker reports whether a block is nothing but the bullet glyph of a
// list item.
func isBulletMarker(block string) bool {
	trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(block), "*_"))
	if trimmed == "o" {
		return true
	}
	runes := []rune(trimmed)
	return len(runes) == 1 && isBulletRune(runes[0])
}

func isBulletRune(char rune) bool {
	if char >= '\uE000' && char <= '\uF8FF' {
		return true
	}
	return strings.ContainsRune("•▪▫◦‣·∙", char)
}

// bulletListItem formats the block that belongs to a bullet marker and reports
// how many blocks it consumed, counted from start.
func bulletListItem(blocks []string, start int) (string, int) {
	for offset, block := range blocks[start:] {
		if strings.TrimSpace(block) == "" {
			continue
		}
		if !canBecomeListItem(block) {
			return "", 0
		}
		lines := strings.Split(strings.TrimSpace(stripPrivateUse(block)), "\n")
		for index := range lines {
			if index == 0 {
				lines[index] = "- " + lines[index]
				continue
			}
			lines[index] = "  " + lines[index]
		}
		return strings.Join(lines, "\n"), offset + 1
	}
	return "", 0
}

func canBecomeListItem(block string) bool {
	first := strings.TrimSpace(strings.Split(block, "\n")[0])
	if headingLinePattern.MatchString(first) || listMarkerPattern.MatchString(first) {
		return false
	}
	return !tableRowPattern.MatchString(block) && !isBulletMarker(block)
}

// stripPrivateUse drops the symbol-font glyphs that no font can render.
func stripPrivateUse(text string) string {
	return strings.Map(func(char rune) rune {
		if char >= '\uE000' && char <= '\uF8FF' {
			return -1
		}
		return char
	}, text)
}

// furnitureToken is one word of a page. core keeps the original spelling so a
// removal pattern can be rebuilt from it; normalized folds case and digits so
// that the same footer counts as equal across pages with different page
// numbers. Punctuation is not part of a token, which makes the comparison
// immune to the spacing and emphasis the Markdown renderer adds.
type furnitureToken struct {
	core       string
	normalized string
}

// stripRunningFurniture removes the running header and footer of a paginated
// document from content.
//
// Detection is confined to the first and the last line of every page, because
// that is where running furniture ends up even when the extractor merges it
// into the adjacent paragraph. Confining it also keeps a repeating turn of
// phrase in the body text from being mistaken for furniture. Only the outermost
// line of a multi-line header or footer is recognized; searching further inward
// would start to consume body text on the pages that do not repeat.
func stripRunningFurniture(content string, pages []string) string {
	if len(pages) < minFurniturePages {
		return content
	}
	for _, atEnd := range []bool{true, false} {
		if pattern := furniturePattern(pages, atEnd); pattern != nil {
			content = pattern.ReplaceAllString(content, "")
		}
	}
	return content
}

// edgeLineTokens returns the words of the last (atEnd) or first non-empty line
// of a page.
func edgeLineTokens(page string, atEnd bool) []furnitureToken {
	lines := strings.Split(page, "\n")
	if atEnd {
		for index := len(lines) - 1; index >= 0; index-- {
			if tokens := tokenizeLine(lines[index]); len(tokens) > 0 {
				return tokens
			}
		}
		return nil
	}
	for _, line := range lines {
		if tokens := tokenizeLine(line); len(tokens) > 0 {
			return tokens
		}
	}
	return nil
}

func tokenizeLine(line string) []furnitureToken {
	words := wordPattern.FindAllString(line, -1)
	tokens := make([]furnitureToken, 0, len(words))
	for _, word := range words {
		tokens = append(tokens, furnitureToken{
			core:       word,
			normalized: digitRunPattern.ReplaceAllString(strings.ToLower(word), "#"),
		})
	}
	return tokens
}

// furniturePattern returns a pattern matching the longest word sequence that
// ends (atEnd) or starts the edge line of more than half of the pages, or nil
// when no such sequence exists.
func furniturePattern(pages []string, atEnd bool) *regexp.Regexp {
	edges := make([][]furnitureToken, 0, len(pages))
	for _, page := range pages {
		if tokens := edgeLineTokens(page, atEnd); len(tokens) > 0 {
			edges = append(edges, tokens)
		}
	}
	if len(edges) < minFurniturePages {
		return nil
	}

	threshold := len(edges) / 2
	for size := maxFurnitureTokens; size >= 1; size-- {
		counts := make(map[string]int)
		samples := make(map[string][]furnitureToken)
		for _, tokens := range edges {
			if len(tokens) < size {
				continue
			}
			slice := tokens[:size]
			if atEnd {
				slice = tokens[len(tokens)-size:]
			}
			key := normalizedKey(slice)
			counts[key]++
			if _, seen := samples[key]; !seen {
				samples[key] = slice
			}
		}
		best, bestCount := "", 0
		for key, count := range counts {
			if count > bestCount || (count == bestCount && key < best) {
				best, bestCount = key, count
			}
		}
		if bestCount > threshold && acceptableFurniture(best) {
			return compileFurniturePattern(samples[best], best)
		}
	}
	return nil
}

// acceptableFurniture rejects candidates that are too short to be a running
// header or footer. Pure page numbers stay acceptable because their pattern is
// anchored to a whole line.
func acceptableFurniture(key string) bool {
	if !letterPattern.MatchString(key) {
		return true
	}
	return len(strings.ReplaceAll(key, " ", "")) >= minFurnitureLength
}

func normalizedKey(tokens []furnitureToken) string {
	parts := make([]string, len(tokens))
	for i, token := range tokens {
		parts[i] = token.normalized
	}
	return strings.Join(parts, " ")
}

// compileFurniturePattern rebuilds a removal pattern from one sample of the
// repeating sequence. Digits become wildcards so that page numbers match, and
// the separators accept any punctuation, so the spacing, line breaks and
// emphasis markers of the rendered Markdown do not matter.
func compileFurniturePattern(tokens []furnitureToken, key string) *regexp.Regexp {
	parts := make([]string, len(tokens))
	for i, token := range tokens {
		parts[i] = generalizeDigits(token.core)
	}
	expression := strings.Join(parts, nonWordRun)
	if letterPattern.MatchString(key) {
		expression = `\b` + expression + `\b`
	} else {
		// A run of bare numbers is only furniture when it stands alone on a
		// line; matching it anywhere would delete numbers from running text.
		expression = `(?m)^` + nonWordRun + expression + nonWordRun + `$`
	}
	pattern, err := regexp.Compile(`(?i)` + expression)
	if err != nil {
		return nil
	}
	return pattern
}

func generalizeDigits(core string) string {
	var builder strings.Builder
	for index := 0; index < len(core); {
		next := index
		for next < len(core) && isASCIIDigit(core[next]) {
			next++
		}
		if next > index {
			builder.WriteString(`[0-9]+`)
			index = next
			continue
		}
		for next < len(core) && !isASCIIDigit(core[next]) {
			next++
		}
		builder.WriteString(regexp.QuoteMeta(core[index:next]))
		index = next
	}
	return builder.String()
}

func isASCIIDigit(char byte) bool {
	return char >= '0' && char <= '9'
}

// demoteCoverPageHeadings turns the extra headings of a cover page into plain
// emphasized paragraphs. A cover page holds a title block rather than sections,
// so every heading after the document title is a font-size artifact.
func demoteCoverPageHeadings(content string, pages []string) string {
	if len(pages) < 2 {
		return content
	}
	cover := pages[0]
	if len(strings.Fields(cover)) > maxCoverPageWords {
		return content
	}
	coverHeadings := make(map[string]bool)
	for _, line := range strings.Split(cover, "\n") {
		if match := headingLinePattern.FindStringSubmatch(line); match != nil {
			coverHeadings[match[2]] = true
		}
	}
	if len(coverHeadings) < 2 {
		return content
	}

	lines := strings.Split(content, "\n")
	found := 0
	for index, line := range lines {
		match := headingLinePattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if !coverHeadings[match[2]] {
			break
		}
		found++
		if found > 1 {
			lines[index] = "**" + match[2] + "**"
		}
	}
	return strings.Join(lines, "\n")
}

// stripUniformBold drops bold markers when practically the whole document is
// bold, which means the weight carries no information and comes from a font
// descriptor rather than from the author.
func stripUniformBold(content string) string {
	var total, bold int
	for _, line := range strings.Split(content, "\n") {
		body := boldCandidate(line)
		if body == "" {
			continue
		}
		total += len([]rune(body))
		if len(body) > 4 && strings.HasPrefix(body, "**") && strings.HasSuffix(body, "**") {
			bold += len([]rune(body))
		}
	}
	if total < minUniformBoldChars || float64(bold) < minUniformBoldRatio*float64(total) {
		return content
	}
	return strings.ReplaceAll(content, "**", "")
}

// boldCandidate returns the part of a line that counts towards the uniform-bold
// ratio, or an empty string for lines that carry no prose.
func boldCandidate(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || tableRowPattern.MatchString(line) || imageOnlyLinePattern.MatchString(line) {
		return ""
	}
	if headingLinePattern.MatchString(trimmed) {
		return ""
	}
	return strings.TrimSpace(listMarkerPattern.ReplaceAllString(trimmed, ""))
}

// tidyMarkdown repairs the whitespace and emphasis debris that removing
// furniture leaves behind.
func tidyMarkdown(content string) string {
	lines := strings.Split(content, "\n")
	for index, line := range lines {
		line = strings.TrimRight(line, " \t")
		line = trailingEmphasis.ReplaceAllString(line, "$1")
		if len(line) <= maxMarkupOnlyLine && markupOnlyPattern.MatchString(line) {
			line = ""
		}
		lines[index] = line
	}
	content = blankRunPattern.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(content)
}
