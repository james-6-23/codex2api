package promptsource

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Markdown extraction rules, applied per heading section:
//
//  1. Labelled prompts: a line such as "**Prompt:**", "提示词：" or
//     "- **Prompt Text:** `...`" followed by inline text, inline code, a
//     fenced code block, a blockquote or a paragraph.
//  2. When a section has no label, its fenced code blocks tagged text/prompt
//     (or untagged) that read like natural-language prompts.
//  3. Tables whose header has a "Prompt" / "提示词" column, one item per row.
//
// Link lists, tables of contents and unrelated tables produce nothing.

var (
	mdHeadingRe = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$`)
	mdFenceRe   = regexp.MustCompile("^(\\s*)(`{3,}|~{3,})\\s*([A-Za-z0-9_+.-]*)")
	// The label may be wrapped in bold, prefixed by a list marker, qualified
	// by a language in parentheses, and closed by an ASCII or full-width colon.
	// mdFieldLabelRe matches any emphasised "**Label:**" line (negative
	// prompt, model, source...): it ends the prompt text above it.
	mdFieldLabelRe = regexp.MustCompile(`^\s*(?:[-*+]\s+|\d+[.)]\s+)?(?:>\s*)?(?:\*\*|__)[^*_\n]{1,40}?(?:\*\*|__)?\s*[:：]`)
	mdLabelRe      = regexp.MustCompile(`(?i)^\s*(?:[-*+]\s+|\d+[.)]\s+)?(?:>\s*)?(?:\*\*|__)?\s*(?:(?:中文|英文|english|chinese|cn|en|zh)\s*)?(?:正向提示词|提示词|提示語|提示语|咒语|positive\s+prompt|prompt\s*text|prompts?)\s*(?:[（(][^）)\n]{0,24}[）)])?\s*(?:\*\*|__)?\s*[:：]\s*(?:\*\*|__)?\s*(.*)$`)
	mdImgTagRe     = regexp.MustCompile(`(?i)<img\b[^>]*?\bsrc\s*=\s*["']([^"']+)["']`)
	mdImgMdRe      = regexp.MustCompile(`!\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	mdLinkRe       = regexp.MustCompile(`\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	mdHTMLTagRe    = regexp.MustCompile(`<[^>]+>`)
	mdURLRe        = regexp.MustCompile(`https?://[^\s)<>"'\]]+`)
	// "(来源 @x)", "(Source: ...)" at the end of a heading is attribution,
	// not part of the title.
	mdTitleAttributionRe = regexp.MustCompile(`(?i)\s*[（(]\s*(?:来源|來源|出处|source|by|via|credit)[^)）]*[)）]\s*$`)
	mdOriginLineRe       = regexp.MustCompile(`(?i)(来源|來源|出处|作者|source|author|credit|by\s)`)
	mdTableSepRe         = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	mdShellLeadRe        = regexp.MustCompile(`^(\$ |# |npm |npx |pnpm |yarn |pip |pip3 |git |curl |wget |docker |cd |brew |go |python |python3 |node |bun |uv |make |sudo |export |set |cargo )`)
)

// Fenced block languages that may hold a prompt. JSON is accepted only after
// an explicit label, since unlabelled JSON is usually configuration.
var mdPromptFenceLangs = map[string]bool{
	"": true, "text": true, "txt": true, "plain": true, "plaintext": true,
	"prompt": true, "markdown": true, "md": true,
}

type mdFence struct {
	start, end int // line indexes of the opening and closing fence
	lang       string
	content    string
}

type mdHeading struct {
	line  int
	level int
	text  string
}

type mdDoc struct {
	lines    []string
	inFence  []bool      // line is inside or on a fence
	fenceAt  map[int]int // opening line -> index into fences
	fences   []mdFence
	headings []mdHeading
}

func parseMarkdown(fc FileContext, text string) []Item {
	doc := scanMarkdown(text)
	var items []Item

	// Section boundaries: preamble plus one section per heading.
	type section struct {
		start, end int // [start, end)
		heading    *mdHeading
		parent     string
	}
	sections := make([]section, 0, len(doc.headings)+1)
	firstStart := len(doc.lines)
	if len(doc.headings) > 0 {
		firstStart = doc.headings[0].line
	}
	sections = append(sections, section{start: 0, end: firstStart})
	stack := make([]mdHeading, 0, 6)
	for i := range doc.headings {
		h := doc.headings[i]
		end := len(doc.lines)
		if i+1 < len(doc.headings) {
			end = doc.headings[i+1].line
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= h.level {
			stack = stack[:len(stack)-1]
		}
		parent := ""
		if len(stack) > 0 && stack[len(stack)-1].level >= 2 {
			parent = stack[len(stack)-1].text
		}
		stack = append(stack, h)
		sections = append(sections, section{start: h.line + 1, end: end, heading: &doc.headings[i], parent: parent})
	}

	for _, sec := range sections {
		title, headingLine, origin := "", sec.start, ""
		if sec.heading != nil {
			title = sec.heading.text
			headingLine = sec.heading.line
			origin = firstURL(doc.lines[sec.heading.line])
		}
		found := doc.labelledPrompts(sec.start, sec.end)
		if len(found) == 0 {
			found = doc.unlabelledFencePrompts(sec.start, sec.end)
		}
		if len(found) == 0 {
			continue
		}
		image := doc.firstImage(sec.start, sec.end)
		if origin == "" {
			origin = doc.originLink(sec.start, sec.end)
		}
		var tags []string
		if sec.parent != "" {
			tags = []string{sec.parent}
		}
		for i, p := range found {
			itemTitle := title
			if len(found) > 1 && itemTitle != "" {
				itemTitle = itemTitle + " (" + strconv.Itoa(i+1) + ")"
			}
			line := p.line
			if sec.heading != nil && len(found) == 1 {
				line = headingLine
			}
			items = append(items, Item{
				Title:     itemTitle,
				Prompt:    p.text,
				Tags:      tags,
				Line:      line + 1,
				OriginURL: origin,
				ImageURL:  image,
			})
		}
	}

	items = append(items, doc.tablePrompts()...)
	return items
}

func scanMarkdown(text string) *mdDoc {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	doc := &mdDoc{lines: strings.Split(text, "\n"), fenceAt: map[int]int{}}
	doc.inFence = make([]bool, len(doc.lines))
	for i := 0; i < len(doc.lines); i++ {
		line := doc.lines[i]
		if m := mdFenceRe.FindStringSubmatch(line); m != nil {
			indent, marker, lang := len(m[1]), m[2], strings.ToLower(m[3])
			end := len(doc.lines)
			for j := i + 1; j < len(doc.lines); j++ {
				t := strings.TrimSpace(doc.lines[j])
				if strings.HasPrefix(t, marker[:3]) && strings.Trim(t, marker[:1]) == "" && len(t) >= len(marker) {
					end = j
					break
				}
			}
			body := doc.lines[i+1 : min(end, len(doc.lines))]
			doc.fenceAt[i] = len(doc.fences)
			doc.fences = append(doc.fences, mdFence{start: i, end: end, lang: lang, content: dedent(body, indent)})
			for k := i; k <= end && k < len(doc.lines); k++ {
				doc.inFence[k] = true
			}
			i = end
			continue
		}
		if m := mdHeadingRe.FindStringSubmatch(line); m != nil {
			doc.headings = append(doc.headings, mdHeading{line: i, level: len(m[1]), text: cleanMarkdownTitle(m[2])})
		}
	}
	return doc
}

type foundPrompt struct {
	text string
	line int
}

func (d *mdDoc) labelledPrompts(start, end int) []foundPrompt {
	var out []foundPrompt
	for i := start; i < end; i++ {
		if d.inFence[i] {
			continue
		}
		m := mdLabelRe.FindStringSubmatch(d.lines[i])
		if m == nil {
			continue
		}
		rest := strings.TrimSpace(strings.Trim(strings.TrimSpace(m[1]), "*_"))
		if code, ok := wholeInlineCode(rest); ok {
			out = append(out, foundPrompt{text: code, line: i})
			continue
		}
		if rest != "" && !isMarkupOnly(rest) {
			// Text after the label, possibly continued on following lines.
			// A plain "Prompt text: ..." sentence is as likely to be prose
			// (a licence note, a tip) as a prompt, so an English label must be
			// emphasised or be a list item; 提示词 labels are unambiguous.
			if !labelIsMarked(d.lines[i]) {
				continue
			}
			parts := []string{stripInlineMarkdown(rest)}
			quoted := strings.HasPrefix(strings.TrimSpace(d.lines[i]), ">")
			j := i + 1
			for ; j < end && !d.inFence[j]; j++ {
				t := strings.TrimSpace(d.lines[j])
				if quoted {
					// Inside a blockquote: continue only on quoted lines.
					if !strings.HasPrefix(t, ">") {
						break
					}
					t = strings.TrimSpace(strings.TrimPrefix(t, ">"))
				}
				if t == "" || isBlockStart(t) || mdLabelRe.MatchString(t) || mdFieldLabelRe.MatchString(t) {
					break
				}
				parts = append(parts, stripInlineMarkdown(t))
			}
			out = append(out, foundPrompt{text: strings.Join(parts, "\n"), line: i})
			i = j - 1
			continue
		}
		// Label alone on its line: take the next block.
		j := i + 1
		for j < end && strings.TrimSpace(d.lines[j]) == "" {
			j++
		}
		if j >= end {
			continue
		}
		if idx, ok := d.fenceAt[j]; ok {
			f := d.fences[idx]
			out = append(out, foundPrompt{text: f.content, line: i})
			i = f.end
			continue
		}
		t := strings.TrimSpace(d.lines[j])
		if strings.HasPrefix(t, ">") {
			var parts []string
			for ; j < end && strings.HasPrefix(strings.TrimSpace(d.lines[j]), ">"); j++ {
				// A second "> **Prompt:**" inside the same quote starts a
				// new prompt; leave it to the outer loop.
				if len(parts) > 0 && (mdLabelRe.MatchString(d.lines[j]) || mdFieldLabelRe.MatchString(d.lines[j])) {
					break
				}
				parts = append(parts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(d.lines[j]), ">")))
			}
			out = append(out, foundPrompt{text: strings.Join(parts, "\n"), line: i})
			i = j - 1
			continue
		}
		if isBlockStart(t) || d.inFence[j] {
			continue
		}
		var parts []string
		for ; j < end && !d.inFence[j]; j++ {
			t := strings.TrimSpace(d.lines[j])
			if t == "" || isBlockStart(t) || mdLabelRe.MatchString(d.lines[j]) || (len(parts) > 0 && mdFieldLabelRe.MatchString(t)) {
				break
			}
			parts = append(parts, stripInlineMarkdown(t))
		}
		if len(parts) > 0 {
			out = append(out, foundPrompt{text: strings.Join(parts, "\n"), line: i})
			i = j - 1
		}
	}
	return out
}

func (d *mdDoc) unlabelledFencePrompts(start, end int) []foundPrompt {
	var out []foundPrompt
	for i := start; i < end; i++ {
		idx, ok := d.fenceAt[i]
		if !ok {
			continue
		}
		f := d.fences[idx]
		if mdPromptFenceLangs[f.lang] && looksLikePrompt(f.content) {
			out = append(out, foundPrompt{text: f.content, line: i})
		}
		i = f.end
	}
	return out
}

func (d *mdDoc) firstImage(start, end int) string {
	for i := start; i < end; i++ {
		if d.inFence[i] {
			continue
		}
		if m := mdImgTagRe.FindStringSubmatch(d.lines[i]); m != nil {
			return m[1]
		}
		if m := mdImgMdRe.FindStringSubmatch(d.lines[i]); m != nil {
			return m[1]
		}
	}
	return ""
}

func (d *mdDoc) originLink(start, end int) string {
	for i := start; i < end; i++ {
		if d.inFence[i] || !mdOriginLineRe.MatchString(d.lines[i]) {
			continue
		}
		if u := firstURL(d.lines[i]); u != "" {
			return u
		}
	}
	return ""
}

func (d *mdDoc) tablePrompts() []Item {
	var items []Item
	for i := 0; i+1 < len(d.lines); i++ {
		if d.inFence[i] || !strings.Contains(d.lines[i], "|") || !mdTableSepRe.MatchString(d.lines[i+1]) {
			continue
		}
		header := splitTableRow(d.lines[i])
		promptCol, titleCol, imageCol, tagCol := -1, -1, -1, -1
		for c, cell := range header {
			switch name := strings.ToLower(stripInlineMarkdown(cell)); {
			case promptCol < 0 && isPromptColumn(name):
				promptCol = c
			case titleCol < 0 && isTitleColumn(name):
				titleCol = c
			case imageCol < 0 && isImageColumn(name):
				imageCol = c
			case tagCol < 0 && isTagColumn(name):
				tagCol = c
			}
		}
		j := i + 2
		for ; j < len(d.lines) && strings.Contains(d.lines[j], "|") && !d.inFence[j]; j++ {
			if promptCol < 0 {
				continue
			}
			row := splitTableRow(d.lines[j])
			if promptCol >= len(row) {
				continue
			}
			item := Item{Prompt: tableCellText(row[promptCol]), Line: j + 1}
			if titleCol >= 0 && titleCol < len(row) {
				item.Title = cleanMarkdownTitle(row[titleCol])
			}
			if imageCol >= 0 && imageCol < len(row) {
				item.ImageURL = firstImageRef(row[imageCol])
			}
			if tagCol >= 0 && tagCol < len(row) {
				item.Tags = []string{cleanMarkdownTitle(row[tagCol])}
			}
			if item.OriginURL == "" {
				for c, cell := range row {
					if c != promptCol && c != imageCol {
						if u := firstURL(cell); u != "" && !isImageURL(u) {
							item.OriginURL = u
							break
						}
					}
				}
			}
			items = append(items, item)
		}
		i = j - 1
	}
	return items
}

var mdMarkedLabelRe = regexp.MustCompile(`^\s*(?:[-*+]\s+|\d+[.)]\s+|>\s*)|\*\*|__|提示|咒语`)

func labelIsMarked(line string) bool {
	return mdMarkedLabelRe.MatchString(line)
}

func isPromptColumn(name string) bool {
	switch name {
	case "prompt", "prompts", "prompt text", "提示词", "提示語", "提示语", "咒语", "正向提示词", "positive prompt":
		return true
	}
	return false
}

func isTitleColumn(name string) bool {
	switch name {
	case "title", "name", "act", "case", "标题", "名称", "名字", "案例", "主题", "场景", "作品":
		return true
	}
	return false
}

func isImageColumn(name string) bool {
	switch name {
	case "image", "images", "preview", "example", "result", "output", "图片", "图像", "效果", "效果图", "示例", "预览", "示例图":
		return true
	}
	return false
}

func isTagColumn(name string) bool {
	switch name {
	case "category", "tag", "tags", "style", "type", "分类", "类别", "标签", "风格", "类型":
		return true
	}
	return false
}

func splitTableRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	var cells []string
	var b strings.Builder
	inCode := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == '\\' && i+1 < len(line) && line[i+1] == '|':
			b.WriteByte('|')
			i++
		case ch == '`':
			inCode = !inCode
			b.WriteByte(ch)
		case ch == '|' && !inCode:
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(ch)
		}
	}
	cells = append(cells, strings.TrimSpace(b.String()))
	return cells
}

var mdBrRe = regexp.MustCompile(`(?i)<br\s*/?>`)

func tableCellText(cell string) string {
	cell = mdBrRe.ReplaceAllString(cell, "\n")
	lines := strings.Split(cell, "\n")
	for i, l := range lines {
		lines[i] = stripInlineMarkdown(l)
	}
	return strings.Join(lines, "\n")
}

func firstImageRef(s string) string {
	if m := mdImgTagRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if m := mdImgMdRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

func isImageURL(u string) bool {
	lower := strings.ToLower(u)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif"} {
		if strings.Contains(lower, ext) {
			return true
		}
	}
	return false
}

func firstURL(s string) string {
	if m := mdLinkRe.FindAllStringSubmatch(s, -1); m != nil {
		for _, mm := range m {
			if u := safeHTTPURL(mm[2]); u != "" && !isImageURL(u) {
				return u
			}
		}
	}
	for _, u := range mdURLRe.FindAllString(s, -1) {
		u = strings.TrimRight(u, ".,;:!?，。；：")
		if !isImageURL(u) {
			return safeHTTPURL(u)
		}
	}
	return ""
}

// wholeInlineCode returns the content when s is a single inline code span.
func wholeInlineCode(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, fence := range []string{"``", "`"} {
		if len(s) > 2*len(fence) && strings.HasPrefix(s, fence) && strings.HasSuffix(s, fence) {
			inner := s[len(fence) : len(s)-len(fence)]
			if !strings.Contains(inner, fence) {
				return strings.TrimSpace(inner), true
			}
		}
	}
	return "", false
}

func isMarkupOnly(s string) bool {
	t := strings.TrimSpace(mdHTMLTagRe.ReplaceAllString(s, ""))
	return strings.Trim(t, "*_`~ ") == ""
}

// isBlockStart reports lines that begin a new Markdown block, ending a
// paragraph that is being collected as a prompt.
func isBlockStart(t string) bool {
	if t == "" {
		return true
	}
	if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "!") ||
		strings.HasPrefix(t, "|") || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "***") ||
		strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
		return true
	}
	if len(t) > 1 && (t[0] == '-' || t[0] == '*' || t[0] == '+') && t[1] == ' ' {
		return true
	}
	return false
}

func stripInlineMarkdown(s string) string {
	// A whole code span is literal: placeholders such as <subject> inside it
	// are prompt text, not HTML.
	if code, ok := wholeInlineCode(s); ok {
		return code
	}
	s = mdImgMdRe.ReplaceAllString(s, "")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdHTMLTagRe.ReplaceAllString(s, "")
	if code, ok := wholeInlineCode(s); ok {
		return code
	}
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	return strings.TrimSpace(s)
}

func cleanMarkdownTitle(s string) string {
	s = stripInlineMarkdown(s)
	s = strings.ReplaceAll(s, "`", "")
	s = strings.TrimSpace(mdTitleAttributionRe.ReplaceAllString(s, ""))
	return collapseSpaces(s)
}

// looksLikePrompt filters untagged code blocks: shell snippets and short
// identifiers are rejected, natural-language text is accepted.
func looksLikePrompt(s string) bool {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) < 30 {
		return false
	}
	first := strings.TrimSpace(firstLine(s))
	if mdShellLeadRe.MatchString(first) || strings.HasPrefix(first, "{") || strings.HasPrefix(first, "[") ||
		strings.HasPrefix(first, "<") || strings.HasPrefix(first, "import ") || strings.HasPrefix(first, "func ") ||
		strings.HasPrefix(first, "const ") || strings.HasPrefix(first, "def ") {
		return false
	}
	words, cjk := 0, 0
	for _, f := range strings.Fields(s) {
		if strings.IndexFunc(f, unicode.IsLetter) >= 0 {
			words++
		}
	}
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			cjk++
		}
	}
	return words >= 6 || cjk >= 15
}

func dedent(lines []string, indent int) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		n := 0
		for n < indent && n < len(l) && (l[n] == ' ' || l[n] == '\t') {
			n++
		}
		out[i] = l[n:]
	}
	return strings.Join(out, "\n")
}
