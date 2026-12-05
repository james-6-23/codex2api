package admin

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/codex2api/internal/i18n"
	"github.com/gin-gonic/gin"
)

// localizedJSONKeys are the JSON keys whose string values (or string arrays)
// carry user-facing status text produced in the Chinese source language.
var localizedJSONKeys = map[string]bool{
	"error":            true,
	"errors":           true,
	"message":          true,
	"detail":           true,
	"warning":          true,
	"warnings":         true,
	"group_bind_error": true,
	"proxy_warning":    true,
}

// localizeJSON rewrites the user-facing text fields (see localizedJSONKeys,
// at any depth) of an already-marshaled JSON document into the language
// requested by r. Source-language requests, documents without translatable
// fields and undecodable input are returned untouched.
func localizeJSON(r *http.Request, data []byte) []byte {
	lang := i18n.FromRequest(r)
	if lang == i18n.Source {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return data
	}
	changed := false
	doc = localizeJSONValue(lang, doc, false, &changed)
	if !changed {
		return data
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return data
	}
	return out
}

func localizeJSONValue(lang string, v any, translate bool, changed *bool) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = localizeJSONValue(lang, child, localizedJSONKeys[k], changed)
		}
	case []any:
		for i, child := range t {
			t[i] = localizeJSONValue(lang, child, translate, changed)
		}
	case string:
		if translate {
			if out := i18n.Translate(lang, t); out != t {
				*changed = true
				return out
			}
		}
	}
	return v
}

// writeLocalizedJSON is c.JSON for payloads that embed user-facing messages
// (batch/import results with per-item errors): the user-facing text fields
// are translated into the request language at serialization time only.
func writeLocalizedJSON(c *gin.Context, status int, v any) {
	if i18n.FromRequest(c.Request) == i18n.Source {
		c.JSON(status, v)
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		c.JSON(status, v)
		return
	}
	c.Data(status, "application/json; charset=utf-8", localizeJSON(c.Request, data))
}
