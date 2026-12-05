package proxy

import (
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/codex2api/proxy/internal/jsonbody"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Images JSON is already the upstream wire format. Only the gateway's model
// mapping and the two downstream response controls need translation.
func (h *Handler) handleNativeImagesJSON(c *gin.Context, endpoint, sentModel, requestModel, effectiveModel string, body []byte) {
	out, err := prepareNativeImagesJSON(body, sentModel, endpoint == "/v1/images/edits")
	if err != nil {
		writeNativeImageInputError(c, err)
		return
	}
	h.forwardNativeImagesRequest(c, endpoint, sentModel, requestModel, effectiveModel, out)
}

func prepareNativeImagesJSON(body []byte, sentModel string, edit bool) ([]byte, error) {
	root := jsonbody.View(body)
	// Other JSON parsers may choose the last duplicate while the gateway's
	// prompt and model checks choose the first. Forward one unambiguous object.
	fields := make(map[string]gjson.Result)
	var duplicate bool
	root.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if _, exists := fields[name]; exists {
			duplicate = true
			return false
		}
		fields[name] = value
		return true
	})
	if !root.IsObject() || duplicate || fields["prompt"].Type != gjson.String {
		return nil, fmt.Errorf("native images require a JSON object with unique fields and a string prompt")
	}
	if _, tier := splitImageModelSizeAlias(sentModel); tier != "" {
		return nil, fmt.Errorf("native images do not support the %s gateway alias; use the base image model and an explicit size", tier)
	}
	if fields["mask"].Exists() {
		return nil, fmt.Errorf("mask is not supported in native image mode")
	}
	for _, field := range []string{"upscale_fit", "partial_images"} {
		if fields[field].Exists() {
			return nil, fmt.Errorf("%s is not supported in native image mode", field)
		}
	}
	if edit {
		images := fields["images"].Array()
		if !fields["images"].IsArray() || len(images) == 0 || len(images) > MaxImageEditInputCount {
			return nil, fmt.Errorf("native edits require an images array with 1 to %d entries", MaxImageEditInputCount)
		}
		for _, ref := range images {
			url := ref.Get("image_url")
			if ref.Get("file_id").Exists() || url.Type != gjson.String || strings.TrimSpace(url.String()) == "" {
				return nil, fmt.Errorf("native edits require images[].image_url; account-scoped file_id is not supported")
			}
		}
	}
	var err error
	if stream := fields["stream"]; stream.Exists() {
		if stream.Type != gjson.False {
			return nil, fmt.Errorf("native images support only stream=false")
		}
		body, err = sjson.DeleteBytes(body, "stream")
		if err != nil {
			return nil, err
		}
	}
	if format := fields["response_format"]; format.Exists() {
		if format.String() != "b64_json" {
			return nil, fmt.Errorf("native images support only response_format=b64_json")
		}
		body, err = sjson.DeleteBytes(body, "response_format")
		if err != nil {
			return nil, err
		}
	}
	if fields["model"].String() != sentModel {
		return sjson.SetBytes(body, "model", sentModel)
	}
	return body, nil
}

func writeNativeImageInputError(c *gin.Context, err error) {
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": clientMessage(c, err.Error())}})
}

func (h *Handler) handleNativeMultipartEdit(c *gin.Context, form *multipart.Form, files []*multipart.FileHeader, sentModel, requestModel, effectiveModel string) {
	release, ok := h.acquireAPIKeyConcurrency(c)
	if !ok {
		return
	}
	if release != nil {
		defer release()
	}
	body, err := nativeMultipartEditJSON(form, files)
	if err != nil {
		writeNativeImageInputError(c, err)
		return
	}
	h.handleNativeImagesJSON(c, "/v1/images/edits", sentModel, requestModel, effectiveModel, body)
}

func nativeMultipartEditJSON(form *multipart.Form, files []*multipart.FileHeader) ([]byte, error) {
	if len(form.File["image"]) > 0 && len(form.File["image[]"]) > 0 {
		return nil, fmt.Errorf("use either image or image[] for native edit uploads")
	}
	for field := range form.File {
		if field != "image" && field != "image[]" {
			return nil, fmt.Errorf("file field %q is not supported in native image mode", field)
		}
	}
	fields := make(map[string]any, len(form.Value)+1)
	for key, values := range form.Value {
		if len(values) != 1 || key == "images" || key == "image" || key == "image[]" {
			return nil, fmt.Errorf("ambiguous multipart field %q", key)
		}
		value := values[0]
		switch key {
		case "n", "output_compression", "partial_images", "frame_count", "frame_duration_ms":
			number, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be an integer", key)
			}
			fields[key] = number
		case "stream":
			flag, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("stream must be a boolean")
			}
			fields[key] = flag
		default:
			fields[key] = value
		}
	}
	images := make([]map[string]string, 0, len(files))
	for _, file := range files {
		dataURL, err := multipartFileToDataURL(file, true)
		if err != nil {
			return nil, err
		}
		images = append(images, map[string]string{"image_url": dataURL})
	}
	fields["images"] = images
	return json.Marshal(fields)
}
