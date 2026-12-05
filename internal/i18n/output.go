package i18n

import (
	"bytes"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// logPrefixRe matches the header written by the standard log package
// (date, time, microseconds, file:line) so only the message is translated.
var logPrefixRe = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} )?(\d{2}:\d{2}:\d{2}(\.\d+)? )?([^\s:]+\.go:\d+: )?`)

// LogWriter translates each log entry into the server language before
// forwarding it. Install it with log.SetOutput(i18n.NewLogWriter(os.Stderr)).
type LogWriter struct {
	mu   sync.Mutex
	out  io.Writer
	lang func() string
}

// NewLogWriter wraps out. The language is read on every write, so changes via
// SetDefault take effect immediately.
func NewLogWriter(out io.Writer) *LogWriter {
	return &LogWriter{out: out, lang: Default}
}

// Write translates one log entry. The standard log package calls Write once
// per entry, so p is a complete line (possibly multi-line) ending in '\n'.
func (w *LogWriter) Write(p []byte) (int, error) {
	lang := w.lang()
	if lang == Source || !hasCJK(string(p)) {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.out.Write(p)
	}
	line := string(p)
	trailing := ""
	if strings.HasSuffix(line, "\n") {
		line, trailing = line[:len(line)-1], "\n"
	}
	prefix := logPrefixRe.FindString(line)
	msg := Translate(lang, line[len(prefix):])
	var buf bytes.Buffer
	buf.Grow(len(prefix) + len(msg) + 1)
	buf.WriteString(prefix)
	buf.WriteString(msg)
	buf.WriteString(trailing)
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.out.Write(buf.Bytes()); err != nil {
		return 0, err
	}
	// Report the caller's byte count so log.Logger doesn't treat it as a short write.
	return len(p), nil
}

// FromRequest picks the response language for an HTTP request:
// X-Codex-Lang header, then Accept-Language, then the server default.
func FromRequest(r *http.Request) string {
	if r == nil {
		return Default()
	}
	if v := r.Header.Get(RequestHeader); v != "" {
		if lang, ok := match(v); ok {
			return lang
		}
	}
	if lang, ok := parseAcceptLanguage(r.Header.Get("Accept-Language")); ok {
		return lang
	}
	return Default()
}

// ForRequest translates text for the language requested by r.
func ForRequest(r *http.Request, text string) string {
	if !hasCJK(text) {
		return text
	}
	return Translate(FromRequest(r), text)
}

// FromAPIRequest picks the language for gateway (downstream API) responses:
// X-Codex-Lang, then the server default. Accept-Language is deliberately
// ignored here — SDKs and GUI clients send it implicitly, and switching the
// language of API error text under an operator's feet (who may match on it)
// must be an explicit opt-in.
func FromAPIRequest(r *http.Request) string {
	if r != nil {
		if v := r.Header.Get(RequestHeader); v != "" {
			if lang, ok := match(v); ok {
				return lang
			}
		}
	}
	return Default()
}

// ForAPIRequest translates gateway output for the language chosen by
// FromAPIRequest.
func ForAPIRequest(r *http.Request, text string) string {
	if !hasCJK(text) {
		return text
	}
	return Translate(FromAPIRequest(r), text)
}

func parseAcceptLanguage(header string) (string, bool) {
	if header == "" {
		return "", false
	}
	type cand struct {
		lang string
		q    float64
		pos  int
	}
	var cands []cand
	for i, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		q := 1.0
		for _, f := range fields[1:] {
			f = strings.TrimSpace(f)
			if strings.HasPrefix(f, "q=") {
				if v, err := strconv.ParseFloat(f[2:], 64); err == nil {
					q = v
				}
			}
		}
		if q <= 0 {
			continue
		}
		if lang, ok := match(fields[0]); ok {
			cands = append(cands, cand{lang, q, i})
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].q > cands[b].q })
	return cands[0].lang, true
}
