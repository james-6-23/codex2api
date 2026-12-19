package promptsource

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"
)

// JSON extraction: the file is either an array of records, or an object
// holding such an array (preferring well-known keys such as "items" or
// "prompts"). Each record is matched against field aliases below. A record
// may carry several prompt variants (e.g. "prompts": [en, zh]); each becomes
// its own item.

var (
	jsonListKeys    = []string{"items", "prompts", "data", "records", "examples", "list", "results", "entries", "cases", "gallery"}
	jsonPromptKeys  = []string{"prompt", "prompts", "prompt_text", "promptText", "prompt_zh", "prompt_cn", "promptZh", "prompt_en", "promptEn", "positive_prompt", "content", "text"}
	jsonTitleKeys   = []string{"title", "title_zh", "titleZh", "title_cn", "title_en", "titleEn", "name", "act", "caption", "slug"}
	jsonTagKeys     = []string{"tags", "categories", "category", "style", "styles", "keywords"}
	jsonImageKeys   = []string{"image", "image_url", "imageUrl", "cover", "cover_url", "preview", "thumbnail", "images", "sourceMedia", "media", "image_urls", "imageUrls"}
	jsonOriginKeys  = []string{"source_url", "sourceUrl", "origin_url", "url", "link", "canonical_url", "tweet_url", "post_url", "source"}
	jsonModelKeys   = []string{"model", "models"}
	maxRecordsPerFn = 50000
)

func parseJSON(fc FileContext, data []byte) []Item {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil
	}
	// Trailing content after the value means the file is not valid JSON.
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	records := findRecordList(root, 0)
	var items []Item
	for _, rec := range records {
		items = append(items, recordItems(fc, rec, 0)...)
		if len(items) >= maxRecordsPerFn {
			break
		}
	}
	return items
}

func parseJSONL(fc FileContext, data []byte) []Item {
	// The whole file is already in memory (bounded by the download limit),
	// so lines are split directly: no per-line size cap can end the parse
	// early and leave the remaining prompts unread.
	var items []Item
	for idx, rawLine := range bytes.Split(data, []byte("\n")) {
		line := idx + 1
		raw := bytes.TrimSpace(rawLine)
		if len(raw) == 0 || raw[0] != '{' {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var rec map[string]any
		if err := dec.Decode(&rec); err != nil {
			continue
		}
		if _, err := dec.Token(); err != io.EOF {
			continue
		}
		items = append(items, recordItems(fc, rec, line)...)
		if len(items) >= maxRecordsPerFn {
			break
		}
	}
	return items
}

// findRecordList returns the most plausible array of prompt records.
func findRecordList(v any, depth int) []map[string]any {
	if depth > 3 {
		return nil
	}
	switch t := v.(type) {
	case []any:
		recs := objectsOf(t)
		if len(recs) > 0 && hasPromptField(recs) {
			return recs
		}
		return nil
	case map[string]any:
		for _, key := range jsonListKeys {
			if child, ok := lookupFold(t, key); ok {
				if recs := findRecordList(child, depth+1); len(recs) > 0 {
					return recs
				}
			}
		}
		// An object with its own explicit prompt field is a record, even
		// when that prompt is a structured object with a "text" field:
		// searching its children would lose the record's title and metadata.
		if hasExplicitPrompt(t) {
			return []map[string]any{t}
		}
		// Otherwise the largest array of prompt records anywhere one level
		// down, including category maps such as {"portrait": [...], ...}.
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var merged []map[string]any
		for _, k := range keys {
			if recs := findRecordList(t[k], depth+1); len(recs) > 0 {
				merged = append(merged, recs...)
			}
		}
		if len(merged) > 0 {
			return merged
		}
		// A single record object.
		if hasPromptField([]map[string]any{t}) {
			return []map[string]any{t}
		}
	}
	return nil
}

func objectsOf(arr []any) []map[string]any {
	out := make([]map[string]any, 0, len(arr))
	for _, el := range arr {
		if m, ok := el.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func hasPromptField(recs []map[string]any) bool {
	// Scan the whole record budget: a dataset may open with metadata or
	// draft records that carry no prompt.
	limit := min(len(recs), maxRecordsPerFn)
	for _, rec := range recs[:limit] {
		for _, key := range jsonPromptKeys {
			if v, ok := lookupFold(rec, key); ok && v != nil {
				if s, isStr := v.(string); !isStr || strings.TrimSpace(s) != "" {
					return true
				}
			}
		}
	}
	return false
}

// hasExplicitPrompt reports a non-empty prompt field other than the generic
// "content"/"text" names.
func hasExplicitPrompt(m map[string]any) bool {
	for _, key := range jsonPromptKeys {
		if key == "content" || key == "text" {
			continue
		}
		if v, ok := lookupFold(m, key); ok && len(promptValues(v)) > 0 {
			return true
		}
	}
	return false
}

func recordItems(fc FileContext, rec map[string]any, line int) []Item {
	// Every explicit prompt field contributes (prompt_zh and prompt_en are
	// both kept). The generic "content"/"text" fields are a fallback and
	// must be plain strings or string lists.
	var prompts []string
	seen := map[string]bool{}
	add := func(values []string) {
		for _, p := range values {
			if h := PromptHash(p); !seen[h] {
				seen[h] = true
				prompts = append(prompts, p)
			}
		}
	}
	for _, key := range jsonPromptKeys {
		if key == "content" || key == "text" {
			continue
		}
		if v, ok := lookupFold(rec, key); ok {
			add(promptValues(v))
		}
	}
	if len(prompts) == 0 {
		for _, key := range []string{"content", "text"} {
			v, ok := lookupFold(rec, key)
			if !ok {
				continue
			}
			if _, isObj := v.(map[string]any); isObj {
				continue
			}
			add(promptValues(v))
			if len(prompts) > 0 {
				break
			}
		}
	}
	if len(prompts) == 0 {
		return nil
	}
	base := Item{
		Title:     firstString(rec, jsonTitleKeys),
		Tags:      stringList(rec, jsonTagKeys),
		ImageURL:  firstString(rec, jsonImageKeys),
		OriginURL: originString(rec),
		Model:     firstString(rec, jsonModelKeys),
		Line:      line,
	}
	items := make([]Item, 0, len(prompts))
	for i, p := range prompts {
		item := base
		item.Prompt = p
		if len(prompts) > 1 && item.Title != "" {
			item.Title = item.Title + " (" + strconv.Itoa(i+1) + ")"
		}
		items = append(items, item)
	}
	return items
}

// promptValues flattens a prompt field. Strings are used as-is; lists may
// hold strings or objects with a text field; any other object is a
// structured (JSON) prompt and is kept as pretty-printed JSON.
func promptValues(v any) []string {
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{t}
	case []any:
		var out []string
		for _, el := range t {
			switch e := el.(type) {
			case string:
				if strings.TrimSpace(e) != "" {
					out = append(out, e)
				}
			case map[string]any:
				if s := firstString(e, []string{"prompt", "text", "content", "value"}); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	case map[string]any:
		// {"en": "...", "zh": "..."} language maps.
		var langs []string
		for _, k := range []string{"zh", "zh-CN", "zh_cn", "cn", "en", "ja", "ko"} {
			if s, ok := lookupFold(t, k); ok {
				if str, isStr := s.(string); isStr && strings.TrimSpace(str) != "" {
					langs = append(langs, str)
				}
			}
		}
		if len(langs) > 0 {
			return langs
		}
		if len(t) == 0 {
			return nil
		}
		pretty, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return nil
		}
		return []string{string(pretty)}
	}
	return nil
}

func lookupFold(m map[string]any, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return nil, false
}

func firstString(m map[string]any, keys []string) string {
	for _, key := range keys {
		v, ok := lookupFold(m, key)
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			if s := strings.TrimSpace(t); s != "" {
				return s
			}
		case []any:
			for _, el := range t {
				if s, ok := el.(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
				if obj, ok := el.(map[string]any); ok {
					if s := firstString(obj, []string{"url", "src", "image", "name"}); s != "" {
						return s
					}
				}
			}
		case map[string]any:
			if s := firstString(t, []string{"zh", "en", "url", "name"}); s != "" {
				return s
			}
		}
	}
	return ""
}

func originString(m map[string]any) string {
	for _, key := range jsonOriginKeys {
		v, ok := lookupFold(m, key)
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			if u := safeHTTPURL(t); u != "" {
				return u
			}
		case map[string]any:
			if u := safeHTTPURL(firstString(t, []string{"url", "link", "href"})); u != "" {
				return u
			}
		}
	}
	return ""
}

func stringList(m map[string]any, keys []string) []string {
	var out []string
	for _, key := range keys {
		v, ok := lookupFold(m, key)
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			for _, part := range strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == '，' || r == '/' || r == '|' }) {
				out = append(out, part)
			}
		case []any:
			for _, el := range t {
				switch e := el.(type) {
				case string:
					out = append(out, e)
				case map[string]any:
					if s := firstString(e, []string{"name", "title", "label"}); s != "" {
						out = append(out, s)
					}
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

// CSV: a header row with a prompt column; optional title/act and tag columns.
func parseCSV(fc FileContext, data []byte) []Item {
	r := csv.NewReader(bytes.NewReader(data))
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil
	}
	promptCol, titleCol, tagCol, imageCol := -1, -1, -1, -1
	for i, h := range header {
		name := strings.ToLower(strings.TrimSpace(strings.Trim(h, "\ufeff\"")))
		switch {
		case promptCol < 0 && (isPromptColumn(name) || name == "prompt_zh" || name == "prompt_en"):
			promptCol = i
		case titleCol < 0 && isTitleColumn(name):
			titleCol = i
		case tagCol < 0 && isTagColumn(name):
			tagCol = i
		case imageCol < 0 && isImageColumn(name):
			imageCol = i
		}
	}
	if promptCol < 0 {
		return nil
	}
	var items []Item
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		if promptCol >= len(rec) {
			continue
		}
		// Physical line of the prompt field: quoted fields may span lines,
		// so a record counter would point permalinks at the wrong row.
		line, _ := r.FieldPos(promptCol)
		item := Item{Prompt: rec[promptCol], Line: line}
		if titleCol >= 0 && titleCol < len(rec) {
			item.Title = rec[titleCol]
		}
		if tagCol >= 0 && tagCol < len(rec) && strings.TrimSpace(rec[tagCol]) != "" {
			item.Tags = []string{rec[tagCol]}
		}
		if imageCol >= 0 && imageCol < len(rec) {
			item.ImageURL = rec[imageCol]
		}
		items = append(items, item)
		if len(items) >= maxRecordsPerFn {
			break
		}
	}
	return items
}
