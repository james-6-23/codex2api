package proxy

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/codex2api/internal/imageproc"
	"github.com/codex2api/internal/imagestore"
	"github.com/codex2api/security/promptfilter"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const tinyPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII="

func TestBuildImagesAPIResponseCloudURL(t *testing.T) {
	// 用本地 httptest 充当 S3 端点：PUT 返回 200 让上传成功；
	// presign 是离线签名，生成的 GET 直链会指向该测试服务器。
	fakeS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"deadbeef"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(fakeS3.Close)

	if err := imagestore.Configure(imagestore.Config{
		Backend:        imagestore.BackendS3,
		Endpoint:       fakeS3.URL,
		Region:         "us-east-1",
		Bucket:         "img-bucket",
		AccessKey:      "AKIAEXAMPLE",
		SecretKey:      "secretexample",
		ForcePathStyle: true,
	}); err != nil {
		t.Fatalf("configure s3: %v", err)
	}
	t.Cleanup(func() {
		_ = imagestore.Configure(imagestore.Config{Backend: imagestore.BackendLocal, LocalDir: t.TempDir()})
	})

	results := []imageCallResult{{Result: tinyPNGBase64, OutputFormat: "png", Model: "gpt-image-2"}}
	out, err := buildImagesAPIResponse(context.Background(), results, 1710000000, nil, results[0], "url", cloudImageURLOnly)
	if err != nil {
		t.Fatalf("buildImagesAPIResponse: %v", err)
	}
	url := gjson.GetBytes(out, "data.0.url").String()
	if !strings.HasPrefix(url, "http") || !strings.Contains(url, "X-Amz-Signature=") {
		t.Fatalf("expected presigned cloud url, got %q", url)
	}
	if strings.HasPrefix(url, "data:") {
		t.Fatalf("should not fall back to data url when S3 configured: %q", url)
	}
}

func TestBuildImagesAPIResponseLocalFallsBackToDataURL(t *testing.T) {
	if err := imagestore.Configure(imagestore.Config{Backend: imagestore.BackendLocal, LocalDir: t.TempDir()}); err != nil {
		t.Fatalf("configure local: %v", err)
	}
	results := []imageCallResult{{Result: tinyPNGBase64, OutputFormat: "png"}}
	out, err := buildImagesAPIResponse(context.Background(), results, 1710000000, nil, results[0], "url", nil)
	if err != nil {
		t.Fatalf("buildImagesAPIResponse: %v", err)
	}
	url := gjson.GetBytes(out, "data.0.url").String()
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Fatalf("expected data url fallback for local backend, got %q", url)
	}
}

func TestImageGalleryPersisterRecordsAssetAndJob(t *testing.T) {
	// 假 S3 端点：PUT 200 让上传成功；presign 离线签名生成直链。
	fakeS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"deadbeef"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(fakeS3.Close)
	if err := imagestore.Configure(imagestore.Config{
		Backend: imagestore.BackendS3, Endpoint: fakeS3.URL, Region: "us-east-1",
		Bucket: "img-bucket", AccessKey: "AKIAEXAMPLE", SecretKey: "secretexample", ForcePathStyle: true,
	}); err != nil {
		t.Fatalf("configure s3: %v", err)
	}
	t.Cleanup(func() {
		_ = imagestore.Configure(imagestore.Config{Backend: imagestore.BackendLocal, LocalDir: t.TempDir()})
	})

	db, err := database.New("sqlite", filepath.Join(t.TempDir(), "codex2api.db"))
	if err != nil {
		t.Fatalf("database.New: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	p := &imageGalleryPersister{
		h:        &Handler{db: db},
		prompt:   "draw a cat",
		apiKeyID: 7,
		model:    "gpt-image-2",
		start:    time.Now(),
	}
	image := imageCallResult{Result: tinyPNGBase64, OutputFormat: "png", Model: "gpt-image-2", Size: "1024x1024"}
	url, ok := p.buildURL(ctx, image, 0)
	if !ok || !strings.Contains(url, "X-Amz-Signature=") {
		t.Fatalf("buildURL ok=%v url=%q", ok, url)
	}
	p.finalize(ctx)

	// 应登记一条 asset，且 storage_path 为 s3:// ref。
	assets, err := db.ListImageAssets(ctx, 1, 10, 0)
	if err != nil {
		t.Fatalf("ListImageAssets: %v", err)
	}
	if assets.Total != 1 || len(assets.Assets) != 1 {
		t.Fatalf("expected 1 asset, got total=%d len=%d", assets.Total, len(assets.Assets))
	}
	asset := assets.Assets[0]
	if !imagestore.IsS3Ref(asset.StoragePath) {
		t.Fatalf("asset storage_path not s3 ref: %q", asset.StoragePath)
	}
	if asset.JobID == 0 {
		t.Fatalf("asset should be linked to a synthetic job, got job_id=0")
	}

	// synthetic job 应存在且标记为成功，携带 api_key_id。
	job, err := db.GetImageGenerationJob(ctx, asset.JobID)
	if err != nil {
		t.Fatalf("GetImageGenerationJob: %v", err)
	}
	if job.Status != database.ImageJobSucceeded {
		t.Fatalf("job status = %q, want succeeded", job.Status)
	}
	if job.APIKeyID != 7 {
		t.Fatalf("job api_key_id = %d, want 7", job.APIKeyID)
	}
}

func tinyPNGByteSize(t *testing.T) int {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(tinyPNGBase64)
	if err != nil {
		t.Fatalf("decode tiny png fixture: %v", err)
	}
	return len(data)
}

func TestBuildImagesResponsesRequestMatchesReferenceChain(t *testing.T) {
	tool := []byte(`{"type":"image_generation","action":"generate","model":"gpt-image-2","size":"1024x1024"}`)

	body := buildImagesResponsesRequest("draw a cat", nil, tool)

	if got := gjson.GetBytes(body, "model").String(); got != defaultImagesMainModel {
		t.Fatalf("responses model = %q, want %q", got, defaultImagesMainModel)
	}
	if got := gjson.GetBytes(body, "tool_choice.type").String(); got != "image_generation" {
		t.Fatalf("tool_choice.type = %q, want image_generation", got)
	}
	if got := gjson.GetBytes(body, "tools.0.type").String(); got != "image_generation" {
		t.Fatalf("tools.0.type = %q, want image_generation", got)
	}
	if got := gjson.GetBytes(body, "tools.0.model").String(); got != "gpt-image-2" {
		t.Fatalf("tools.0.model = %q, want gpt-image-2", got)
	}
	if got := gjson.GetBytes(body, "input.0.content.0.text").String(); got != "draw a cat" {
		t.Fatalf("prompt = %q, want draw a cat", got)
	}
}

func TestBuildImagesResponsesRequestCarriesMaxEditImages(t *testing.T) {
	if MaxImageEditInputCount != 16 {
		t.Fatalf("MaxImageEditInputCount = %d, want 16（对齐官方 gpt-image 编辑上限）", MaxImageEditInputCount)
	}

	images := make([]string, MaxImageEditInputCount)
	for i := range images {
		images[i] = fmt.Sprintf("data:image/png;base64,IMG%d", i)
	}
	body := buildImagesResponsesRequest("edit these", images, nil)

	parts := gjson.GetBytes(body, "input.0.content").Array()
	if len(parts) != MaxImageEditInputCount+1 {
		t.Fatalf("content parts = %d, want %d（1 条文本 + %d 张图）", len(parts), MaxImageEditInputCount+1, MaxImageEditInputCount)
	}
	for i, part := range parts[1:] {
		if got := part.Get("type").String(); got != "input_image" {
			t.Fatalf("content[%d].type = %q, want input_image", i+1, got)
		}
		if got := part.Get("image_url").String(); got != images[i] {
			t.Fatalf("content[%d].image_url = %q, want %q", i+1, got, images[i])
		}
	}
}

func TestResponsesBodyHasImageGenerationTool(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want bool
	}{
		{"tool", []byte(`{"tools":[{"type":"image_generation","model":"gpt-image-2"}]}`), true},
		{"object_choice", []byte(`{"tool_choice":{"type":"image_generation"}}`), true},
		{"string_choice", []byte(`{"tool_choice":"image_generation"}`), true},
		{"function_tool", []byte(`{"tools":[{"type":"function","name":"lookup"}]}`), false},
		{"empty", []byte(`{}`), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := responsesBodyHasImageGenerationTool(tc.body); got != tc.want {
				t.Fatalf("responsesBodyHasImageGenerationTool() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResponsesBodyRequestsImageGenerationIgnoresDefaultInjectedTool(t *testing.T) {
	prepared, _ := PrepareResponsesBody([]byte(`{"model":"gpt-5.5","input":"hello"}`))
	if !responsesBodyHasImageGenerationTool(prepared) {
		t.Fatalf("test setup expected prepared body to include default image tool: %s", prepared)
	}
	if responsesBodyRequestsImageGeneration(prepared) {
		t.Fatalf("default injected image tool should not force HTTP image path: %s", prepared)
	}
}

func TestResponsesBodyRequestsImageGenerationDetectsExplicitIntent(t *testing.T) {
	cases := []struct {
		name string
		body []byte
	}{
		{"object_choice", []byte(`{"model":"gpt-5.5","tool_choice":{"type":"image_generation"}}`)},
		{"string_choice", []byte(`{"model":"gpt-5.5","tool_choice":"image_generation"}`)},
		{"image_model", []byte(`{"model":"gpt-image-2","prompt":"draw a cat"}`)},
		{"top_level_option", []byte(`{"model":"gpt-5.5","input":"draw a cat","size":"1024x1024"}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !responsesBodyRequestsImageGeneration(tc.body) {
				t.Fatalf("responsesBodyRequestsImageGeneration() = false, want true for %s", tc.body)
			}
		})
	}
}

func TestResponsesBodyHasNaturalImageGenerationIntent(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want bool
	}{
		{
			name: "chinese_direct_generation",
			body: []byte(`{"model":"gpt-5.5","input":"帮我生成一张赛博朋克风格的猫图片"}`),
			want: true,
		},
		{
			name: "prompt_compat_generation",
			body: []byte(`{"model":"gpt-5.5","prompt":"画一张水彩风的山景"}`),
			want: true,
		},
		{
			name: "meme_generation_not_table",
			body: []byte(`{"model":"gpt-5.5","input":"生成一张表情包"}`),
			want: true,
		},
		{
			name: "image_edit_text_part",
			body: []byte(`{"model":"gpt-5.5","input":[{"role":"user","content":[{"type":"input_text","text":"edit this image to make the background blue"}]}]}`),
			want: true,
		},
		{
			name: "plain_chat",
			body: []byte(`{"model":"gpt-5.5","input":"hello, explain this error"}`),
			want: false,
		},
		{
			name: "script_request",
			body: []byte(`{"model":"gpt-5.5","input":"帮我写一个生成图片的 Python 脚本"}`),
			want: false,
		},
		{
			name: "api_question",
			body: []byte(`{"model":"gpt-5.5","input":"介绍一下 image generation API 怎么调用"}`),
			want: false,
		},
		{
			name: "table_request",
			body: []byte(`{"model":"gpt-5.5","input":"生成一张表格对比这些方案"}`),
			want: false,
		},
		{
			name: "diagram_code_request",
			body: []byte(`{"model":"gpt-5.5","input":"生成一张架构图的 Mermaid 代码"}`),
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := responsesBodyHasNaturalImageGenerationIntent(tc.body); got != tc.want {
				t.Fatalf("responsesBodyHasNaturalImageGenerationIntent() = %v, want %v for %s", got, tc.want, tc.body)
			}
		})
	}
}

func TestRawResponsesBodyShouldForceHTTPForImageGeneration(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want bool
	}{
		{"explicit_tool_choice", []byte(`{"model":"gpt-5.5","tool_choice":{"type":"image_generation"}}`), true},
		{"natural_language_generation", []byte(`{"model":"gpt-5.5","input":"生成一张未来城市海报"}`), true},
		{"image_only_model", []byte(`{"model":"gpt-image-2","prompt":"draw a cat"}`), true},
		{"top_level_option", []byte(`{"model":"gpt-5.5","input":"hi","size":"1024x1024"}`), true},
		{"plain_request", []byte(`{"model":"gpt-5.5","input":"hello"}`), false},
		{"image_generation_code_request", []byte(`{"model":"gpt-5.5","input":"帮我写一个生成图片的 Python 脚本"}`), false},
		// issue #304: 注入的 image_generation 工具但无 tool_choice / 无自然语言意图，
		// 不应因工具单纯存在而强制 HTTP，普通请求继续走 WS。
		{"injected_tool_without_intent", []byte(`{"model":"gpt-5.5","input":"hello","tools":[{"type":"image_generation"}]}`), false},
		{"injected_tool_plain_chat", []byte(`{"model":"gpt-5.5","input":"解释一下这段报错","tools":[{"type":"image_generation","model":"gpt-image-2"},{"type":"function","name":"lookup"}]}`), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rawResponsesBodyShouldForceHTTPForImageGeneration(tc.body); got != tc.want {
				t.Fatalf("rawResponsesBodyShouldForceHTTPForImageGeneration() = %v, want %v for %s", got, tc.want, tc.body)
			}
		})
	}
}

func TestStripResponsesImageGenerationToolRemovesInjectedTool(t *testing.T) {
	// PrepareResponsesBody 默认给普通请求注入 image_generation 工具 + 桥接 instructions；WS 路径需全部剥离。
	prepared, _ := PrepareResponsesBody([]byte(`{"model":"gpt-5.5","input":"hello"}`))
	if !responsesBodyHasImageGenerationTool(prepared) {
		t.Fatalf("setup: prepared body should contain injected image tool: %s", prepared)
	}
	stripped := stripResponsesImageGenerationTool(prepared)
	if responsesBodyHasImageGenerationTool(stripped) {
		t.Fatalf("stripped body should not contain image tool: %s", stripped)
	}
	if strings.Contains(string(stripped), "image_generation") {
		t.Fatalf("stripped body should not mention image_generation anywhere: %s", stripped)
	}
}

func TestStripResponsesImageGenerationToolPreservesUserInstructions(t *testing.T) {
	prepared, _ := PrepareResponsesBody([]byte(`{"model":"gpt-5.5","input":"hello","instructions":"You are a helpful assistant."}`))
	stripped := stripResponsesImageGenerationTool(prepared)
	instructions := gjson.GetBytes(stripped, "instructions").String()
	if !strings.Contains(instructions, "You are a helpful assistant.") {
		t.Fatalf("user instructions should be preserved: %s", stripped)
	}
	if strings.Contains(instructions, codexImageGenerationBridgeMarker) {
		t.Fatalf("bridge instructions should be removed: %s", stripped)
	}
}

func TestStripResponsesImageGenerationToolKeepsOtherTools(t *testing.T) {
	body := []byte(`{"tools":[{"type":"function","name":"lookup"},{"type":"image_generation","model":"gpt-image-2"}],"tool_choice":{"type":"image_generation"}}`)
	stripped := stripResponsesImageGenerationTool(body)
	if responsesBodyHasImageGenerationTool(stripped) {
		t.Fatalf("image tool/choice should be removed: %s", stripped)
	}
	tools := gjson.GetBytes(stripped, "tools").Array()
	if len(tools) != 1 || tools[0].Get("type").String() != "function" {
		t.Fatalf("function tool should be preserved: %s", stripped)
	}
	if gjson.GetBytes(stripped, "tool_choice").Exists() {
		t.Fatalf("image tool_choice should be removed: %s", stripped)
	}
}

func TestStripResponsesImageGenerationToolNoopWithoutImageTool(t *testing.T) {
	body := []byte(`{"tools":[{"type":"function","name":"lookup"}]}`)
	stripped := stripResponsesImageGenerationTool(body)
	if gjson.GetBytes(stripped, "tools.0.type").String() != "function" {
		t.Fatalf("non-image tools should be untouched: %s", stripped)
	}
}

func TestTranslateRequestDoesNotFlagPlainChatAsImageGeneration(t *testing.T) {
	// Chat 入口用 codexBody 判定，TranslateRequest 不应注入图片工具，否则普通对话会被误判强制 HTTP。
	codexBody, err := TranslateRequest([]byte(`{"model":"gpt-5.5","messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		t.Fatalf("TranslateRequest: %v", err)
	}
	if rawResponsesBodyShouldForceHTTPForImageGeneration(codexBody) {
		t.Fatalf("plain chat request should not be flagged as image generation: %s", codexBody)
	}
}

func TestNextImageAccountPrefersPlusOrHigherPlan(t *testing.T) {
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4"})
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "free-token", PlanType: "free"})
	store.AddAccount(&auth.Account{DBID: 2, AccessToken: "plus-token", PlanType: "plus"})
	handler := &Handler{store: store}

	account, _ := handler.nextImageAccount(nil, 0, nil, "", requestSessionIdentity{})
	if account == nil {
		t.Fatal("nextImageAccount returned nil")
	}
	defer store.Release(account)

	if account.DBID != 2 {
		t.Fatalf("nextImageAccount picked account %d, want plus account 2", account.DBID)
	}
}

func TestNextImageAccountFallsBackToFreeWhenNoPaidAccountAvailable(t *testing.T) {
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4"})
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "free-token", PlanType: "free"})
	handler := &Handler{store: store}

	account, _ := handler.nextImageAccount(nil, 0, nil, "", requestSessionIdentity{})
	if account == nil {
		t.Fatal("nextImageAccount returned nil")
	}
	defer store.Release(account)

	if account.DBID != 1 {
		t.Fatalf("nextImageAccount picked account %d, want fallback free account 1", account.DBID)
	}
}

func TestAppendImageStyleToPrompt(t *testing.T) {
	got := AppendImageStyleToPrompt("draw a cat", "cinematic sticker")
	if !strings.Contains(got, "draw a cat") || !strings.Contains(got, "Style guidance: cinematic sticker") {
		t.Fatalf("styled prompt = %q", got)
	}
	if got := AppendImageStyleToPrompt("draw a cat", " "); got != "draw a cat" {
		t.Fatalf("unstyled prompt = %q, want draw a cat", got)
	}
}

func TestNormalizeImageToolModelAliases(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		want     string
		wantSize string
	}{
		{name: "default model", model: "gpt-image-2", want: "gpt-image-2", wantSize: defaultImages1KSize},
		{name: "2k alias", model: "gpt-image-2-2k", want: "gpt-image-2", wantSize: defaultImages2KSize},
		{name: "4k alias", model: "gpt-image-2-4k", want: "gpt-image-2", wantSize: defaultImages4KSize},
		{name: "other image model", model: "gpt-image-1.5", want: "gpt-image-1.5", wantSize: ""},
		{name: "2.5 flare", model: "gpt-image-2.5-flare", want: "gpt-image-2.5-flare", wantSize: defaultImages1KSize},
		{name: "2.5 flare 2k", model: "gpt-image-2.5-flare-2k", want: "gpt-image-2.5-flare", wantSize: defaultImages2KSize},
		{name: "2.5 sunburst 4k", model: "gpt-image-2.5-sunburst-4k", want: "gpt-image-2.5-sunburst", wantSize: defaultImages4KSize},
		{name: "2.5 dated snapshot passthrough", model: "gpt-image-2.5-flare-2026-09-08", want: "gpt-image-2.5-flare-2026-09-08", wantSize: defaultImages1KSize},
		{name: "2.5 dated snapshot 4k", model: "gpt-image-2.5-sunburst-2026-09-08-4k", want: "gpt-image-2.5-sunburst-2026-09-08", wantSize: defaultImages4KSize},
		{name: "2.6 flare", model: "gpt-image-2.6-flare", want: "gpt-image-2.6-flare", wantSize: defaultImages1KSize},
		{name: "2.6 flare 2k", model: "gpt-image-2.6-flare-2k", want: "gpt-image-2.6-flare", wantSize: defaultImages2KSize},
		{name: "2.6 sunburst 4k", model: "gpt-image-2.6-sunburst-4k", want: "gpt-image-2.6-sunburst", wantSize: defaultImages4KSize},
		{name: "2.6 base", model: "gpt-image-2.6", want: "gpt-image-2.6", wantSize: defaultImages1KSize},
		{name: "2.6 base 4k", model: "gpt-image-2.6-4k", want: "gpt-image-2.6", wantSize: defaultImages4KSize},
		{name: "uppercase alias", model: "GPT-Image-2-4K", want: "gpt-image-2", wantSize: defaultImages4KSize},
		{name: "empty defaults", model: "", want: "gpt-image-2", wantSize: defaultImages1KSize},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, gotSize := normalizeImageToolModel(test.model)
			if got != test.want || gotSize != test.wantSize {
				t.Fatalf("normalizeImageToolModel(%q) = (%q, %q), want (%q, %q)", test.model, got, gotSize, test.want, test.wantSize)
			}
		})
	}
}

func TestNormalizeImageToolModelForPromptInfersAspect(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		prompt   string
		want     string
		wantSize string
	}{
		{
			name:     "1k landscape prompt",
			model:    defaultImagesToolModel,
			prompt:   "desktop wallpaper, wide cinematic city",
			want:     defaultImagesToolModel,
			wantSize: defaultImages1KLandscapeSize,
		},
		{
			name:     "2k portrait prompt",
			model:    imageModel2KAlias,
			prompt:   "mobile wallpaper portrait neon cat",
			want:     defaultImagesToolModel,
			wantSize: defaultImages2KPortraitSize,
		},
		{
			name:     "4k square prompt",
			model:    imageModel4KAlias,
			prompt:   "square app icon logo",
			want:     defaultImagesToolModel,
			wantSize: defaultImages4KSquareSize,
		},
		{
			name:     "4k no prompt keeps default",
			model:    imageModel4KAlias,
			prompt:   "a detailed fantasy city",
			want:     defaultImagesToolModel,
			wantSize: defaultImages4KSize,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, gotSize := normalizeImageToolModelForPrompt(test.model, test.prompt)
			if got != test.want || gotSize != test.wantSize {
				t.Fatalf("normalizeImageToolModelForPrompt(%q, %q) = (%q, %q), want (%q, %q)", test.model, test.prompt, got, gotSize, test.want, test.wantSize)
			}
		})
	}
}

func TestSetDefaultImageToolSizePreservesExplicitSize(t *testing.T) {
	tool := []byte(`{"type":"image_generation","model":"gpt-image-2","size":"1536x1024"}`)

	got := setDefaultImageToolSize(tool, defaultImages4KSize)

	if size := gjson.GetBytes(got, "size").String(); size != "1536x1024" {
		t.Fatalf("size = %q, want explicit size", size)
	}
}

func TestValidateGPTImage2Size(t *testing.T) {
	tests := []struct {
		name    string
		size    string
		wantErr bool
	}{
		{name: "auto", size: "auto"},
		{name: "1k", size: defaultImages1KSize},
		{name: "2k square", size: defaultImages2KSize},
		{name: "4k landscape", size: defaultImages4KSize},
		{name: "4k portrait", size: "2160x3840"},
		{name: "too many pixels", size: "5000x5000", wantErr: true},
		{name: "too wide", size: "4096x1024", wantErr: true},
		{name: "not multiple of 16", size: "1025x1024", wantErr: true},
		{name: "bad format", size: "1024*1024", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateGPTImage2Size(test.size)
			if test.wantErr && err == nil {
				t.Fatalf("validateGPTImage2Size(%q) expected error", test.size)
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateGPTImage2Size(%q) unexpected error: %v", test.size, err)
			}
		})
	}
}

func TestValidateResponsesImageGenerationSizes(t *testing.T) {
	valid := []byte(`{"tools":[{"type":"image_generation","model":"gpt-image-2","size":"3840x2160"}]}`)
	if err := validateResponsesImageGenerationSizes(valid); err != nil {
		t.Fatalf("valid image_generation size returned error: %v", err)
	}

	invalid := []byte(`{"tools":[{"type":"image_generation","model":"gpt-image-2","size":"5000x5000"}]}`)
	if err := validateResponsesImageGenerationSizes(invalid); err == nil {
		t.Fatal("expected invalid image_generation size error")
	}

	nonString := []byte(`{"tools":[{"type":"image_generation","model":"gpt-image-2","size":1024}]}`)
	if err := validateResponsesImageGenerationSizes(nonString); err == nil {
		t.Fatal("expected non-string image_generation size error")
	}

	otherModel := []byte(`{"tools":[{"type":"image_generation","model":"gpt-image-1.5","size":"5000x5000"}]}`)
	if err := validateResponsesImageGenerationSizes(otherModel); err != nil {
		t.Fatalf("non gpt-image-2 size should be ignored, got %v", err)
	}
}

func TestBuildImagesResponsesRequestIncludesEditImages(t *testing.T) {
	tool := []byte(`{"type":"image_generation","action":"edit","model":"gpt-image-2"}`)

	body := buildImagesResponsesRequest("replace background", []string{"https://example.com/source.png"}, tool)

	if got := gjson.GetBytes(body, "tools.0.action").String(); got != "edit" {
		t.Fatalf("tools.0.action = %q, want edit", got)
	}
	if got := gjson.GetBytes(body, "input.0.content.1.type").String(); got != "input_image" {
		t.Fatalf("input image type = %q, want input_image", got)
	}
	if got := gjson.GetBytes(body, "input.0.content.1.image_url").String(); got != "https://example.com/source.png" {
		t.Fatalf("input image URL = %q", got)
	}
}

func TestCollectImagesResponseBuildsOpenAIImagePayload(t *testing.T) {
	upstream := `data: {"type":"response.completed","response":{"created_at":1710000000,"usage":{"input_tokens":5,"output_tokens":9},"tool_usage":{"image_gen":{"images":1,"input_tokens":34,"output_tokens":1756}},"tools":[{"type":"image_generation","model":"gpt-image-2","output_format":"png","quality":"high","size":"1024x1024"}],"output":[{"type":"image_generation_call","result":"` + tinyPNGBase64 + `","revised_prompt":"draw a cat","output_format":"png"}]}}` + "\n\n"

	out, usage, imageCount, imageLogInfo, err := collectImagesResponse(context.Background(), strings.NewReader(upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{})
	if err != nil {
		t.Fatalf("collectImagesResponse returned error: %v", err)
	}
	if imageCount != 1 {
		t.Fatalf("imageCount = %d, want 1", imageCount)
	}
	if imageLogInfo.Count != 1 || imageLogInfo.Width != 1 || imageLogInfo.Height != 1 || imageLogInfo.Bytes != tinyPNGByteSize(t) {
		t.Fatalf("imageLogInfo = %#v, want count=1 size=1x1 bytes=%d", imageLogInfo, tinyPNGByteSize(t))
	}
	if usage == nil || usage.InputTokens != 34 || usage.OutputTokens != 1756 {
		t.Fatalf("usage = %#v, want image usage input=34 output=1756", usage)
	}
	if got := gjson.GetBytes(out, "data.0.b64_json").String(); got != tinyPNGBase64 {
		t.Fatalf("b64_json = %q, want tiny PNG", got)
	}
	if got := gjson.GetBytes(out, "data.0.bytes").Int(); got != int64(tinyPNGByteSize(t)) {
		t.Fatalf("bytes = %d, want %d", got, tinyPNGByteSize(t))
	}
	if got := gjson.GetBytes(out, "data.0.width").Int(); got != 1 {
		t.Fatalf("width = %d, want 1", got)
	}
	if got := gjson.GetBytes(out, "data.0.height").Int(); got != 1 {
		t.Fatalf("height = %d, want 1", got)
	}
	if got := gjson.GetBytes(out, "model").String(); got != "gpt-image-2" {
		t.Fatalf("model = %q, want gpt-image-2", got)
	}
	if got := gjson.GetBytes(out, "usage.images").Int(); got != 1 {
		t.Fatalf("usage.images = %d, want 1", got)
	}
}

func TestCollectImagesResponseUsesUpstreamFailureMessage(t *testing.T) {
	upstream := `data: {"type":"response.failed","response":{"error":{"code":"server_error","message":"An error occurred while processing your request. Please include the request ID req-123."}}}` + "\n\n"

	_, _, _, _, err := collectImagesResponse(context.Background(), strings.NewReader(upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{})
	if err == nil {
		t.Fatal("collectImagesResponse returned nil error")
	}
	if got := err.Error(); !strings.Contains(got, "server_error") || !strings.Contains(got, "req-123") {
		t.Fatalf("error = %q, want upstream code and request id", got)
	}
}

func TestCollectImagesResponseClassifiesNoOutputOutcomes(t *testing.T) {
	tests := []struct {
		name       string
		upstream   string
		kind       imageNoOutputKind
		statusCode int
		retry      bool
		code       string
		message    string
	}{
		{
			name:       "explicit safety refusal text",
			upstream:   `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"I cannot generate this because it violates the safety policy"}]}]}}` + "\n\n",
			kind:       imageNoOutputSafety,
			statusCode: http.StatusBadRequest,
			code:       "content_policy_violation",
		},
		{
			name:       "plain text capability fallback",
			upstream:   `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"Try describing the scene in more detail."}]}]}}` + "\n\n",
			kind:       imageNoOutputUnavailable,
			statusCode: http.StatusBadGateway,
			retry:      true,
			code:       "image_generation_unavailable",
			// issue #589：模型说了什么必须带回给调用方，不能只回一句固定文案。
			message: "Upstream did not execute image generation; model replied: Try describing the scene in more detail.",
		},
		{
			name:       "chinese natural-language policy refusal",
			upstream:   `data: {"type":"response.output_text.delta","delta":"抱歉，我无法生成真实公众人物的照片。"}` + "\n\n" + `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"抱歉，我无法生成真实公众人物的照片。"}]}]}}` + "\n\n",
			kind:       imageNoOutputSafety,
			statusCode: http.StatusBadRequest,
			code:       "content_policy_violation",
			message:    "抱歉，我无法生成真实公众人物的照片。",
		},
		{
			name:       "capability-loss wording without a policy subject stays retryable",
			upstream:   `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"I can't generate images right now."}]}]}}` + "\n\n",
			kind:       imageNoOutputUnavailable,
			statusCode: http.StatusBadGateway,
			retry:      true,
			code:       "image_generation_unavailable",
			message:    "model replied: I can't generate images right now.",
		},
		{
			name:       "empty completed response",
			upstream:   `data: {"type":"response.completed","response":{"output":[]}}` + "\n\n",
			kind:       imageNoOutputEmpty,
			statusCode: http.StatusBadGateway,
			retry:      true,
			code:       "image_generation_empty_output",
		},
		{
			name:       "incomplete generation",
			upstream:   `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}` + "\n\n",
			kind:       imageNoOutputIncomplete,
			statusCode: http.StatusBadGateway,
			retry:      true,
			code:       "response_incomplete",
		},
		{
			name:       "incomplete content filter",
			upstream:   `data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}` + "\n\n",
			kind:       imageNoOutputSafety,
			statusCode: http.StatusBadRequest,
			code:       "content_policy_violation",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, _, err := collectImagesResponse(context.Background(), strings.NewReader(tt.upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{})
			outcome := imageNoOutputDetails(err)
			if outcome == nil || outcome.kind != tt.kind {
				t.Fatalf("outcome = %#v err=%v, want kind %s", outcome, err, tt.kind)
			}
			statusCode, payload := imageErrorResponse(err)
			if statusCode != tt.statusCode || payload["error"].(gin.H)["code"] != tt.code {
				t.Fatalf("response = (%d, %#v), want status=%d code=%s", statusCode, payload, tt.statusCode, tt.code)
			}
			if tt.message != "" {
				if got, _ := payload["error"].(gin.H)["message"].(string); !strings.Contains(got, tt.message) {
					t.Fatalf("message = %q, want it to contain %q", got, tt.message)
				}
			}
			generalRetries := 0
			if got := shouldRetryImageStreamError(err, &generalRetries, 0, 0, maxImageAttempts); got != tt.retry {
				t.Fatalf("retry = %t, want %t", got, tt.retry)
			}
		})
	}
}

func TestIsImageContentPolicyRefusalHeuristics(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"This request was blocked by our content policy.", true},
		{"抱歉，我无法生成真实公众人物的照片。", true},
		{"我不能创建包含未成年人的图片。", true},
		{"I can't create images of real people, but I can draw a stylized character instead.", true},
		{"Sorry, I cannot generate explicit or sexual content.", true},
		{"这个请求不符合使用规范，无法生成。", true},
		// 只有拒绝措辞、没有政策主题：更像账号缺图片工具，必须保持可换号重试。
		{"I can't generate images right now.", false},
		{"抱歉，我目前无法生成图片。", false},
		{"Try describing the scene in more detail.", false},
		{"Here is a description of the scene you asked for.", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isImageContentPolicyRefusal(tc.text); got != tc.want {
			t.Errorf("isImageContentPolicyRefusal(%q) = %t, want %t", tc.text, got, tc.want)
		}
	}
}

func TestImageModelReplyPreviewIsSingleLineAndRuneBounded(t *testing.T) {
	if got := imageModelReplyPreview("  first line\n\n  second\tline  "); got != "first line second line" {
		t.Fatalf("preview = %q, want whitespace collapsed", got)
	}
	long := strings.Repeat("图", imageModelReplyPreviewMaxRunes+50)
	got := imageModelReplyPreview(long)
	if !utf8.ValidString(got) {
		t.Fatalf("preview must not cut a rune in half: %q", got)
	}
	if !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) != imageModelReplyPreviewMaxRunes+1 {
		t.Fatalf("preview = %d runes (ellipsis=%t), want %d runes plus an ellipsis", utf8.RuneCountInString(got), strings.HasSuffix(got, "…"), imageModelReplyPreviewMaxRunes)
	}
	if got := imageModelReplyPreview(""); got != "" {
		t.Fatalf("empty preview = %q", got)
	}
}

func TestStreamImagesNoOutputFailureStaysPrivateBeforeImageOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := `data: {"type":"response.output_text.delta","delta":"Image generation is temporarily unavailable"}` + "\n\n" +
		`data: {"type":"response.completed","response":{"output":[]}}` + "\n\n"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	handler := &Handler{}

	_, imageCount, _, _, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{})
	if outcome := imageNoOutputDetails(err); outcome == nil || outcome.kind != imageNoOutputUnavailable {
		t.Fatalf("stream outcome = %#v err=%v", outcome, err)
	}
	if imageCount != 0 || wroteImageOutput {
		t.Fatalf("image output = (count=%d wrote=%t), want none", imageCount, wroteImageOutput)
	}
	if body := recorder.Body.String(); strings.Contains(body, "temporarily unavailable") || strings.Contains(body, "event: error") {
		t.Fatalf("retryable pre-output failure leaked downstream: %q", body)
	}
}

func TestImageReadersHonorExplicitSSEErrorEvent(t *testing.T) {
	upstream := "event: error\n" +
		`data: {"type":"invalid_request_error","error":{"message":"explicit image failure"}}` + "\n\n"

	_, _, _, _, err := collectImagesResponse(context.Background(), strings.NewReader(upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{})
	if err == nil || !strings.Contains(err.Error(), "explicit image failure") {
		t.Fatalf("collectImagesResponse error = %v, want explicit SSE error", err)
	}

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	handler := &Handler{}

	_, imageCount, _, _, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{})
	if err == nil || !strings.Contains(err.Error(), "explicit image failure") {
		t.Fatalf("streamImagesResponse error = %v, want explicit SSE error", err)
	}
	if imageCount != 0 || wroteImageOutput {
		t.Fatalf("image output = (count=%d, wrote=%t), want no committed output", imageCount, wroteImageOutput)
	}
	if body := recorder.Body.String(); strings.Contains(body, "explicit image failure") || strings.Contains(body, "event: error") {
		t.Fatalf("pre-output explicit SSE error leaked downstream: %q", body)
	}
}

func TestForwardImagesSelectiveRetryBuffersWholeExplicitErrorAttempt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
	})
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{
		Enabled:    true,
		ErrorCodes: []string{"future_image_failure"},
	}
	ApplyRuntimeSettings(nextRuntime)

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `data: {"type":"response.image_generation_call.partial_image","partial_image_b64":"ZmFpbGVkLXBhcnRpYWw=","partial_image_index":0}`+"\n\n")
			_, _ = fmt.Fprint(w, `event: error`+"\n"+`data: {"type":"future_image_failure","error":{"message":"must stay upstream"}}`+"\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"created_at":1710000000,"output":[{"type":"image_generation_call","result":"`+tinyPNGBase64+`","output_format":"png"}]}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-selective-replay-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
	})
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "image-test-token", PlanType: "plus", AccountID: "image-test-account"})
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil).WithContext(requestCtx)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw a test image","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", true)

	body := recorder.Body.String()
	if got := calls.Load(); got != 2 {
		t.Fatalf("upstream calls = %d, want 2; body=%q", got, body)
	}
	if !strings.Contains(body, tinyPNGBase64) || !strings.Contains(body, "image_generation.completed") {
		t.Fatalf("successful image replay missing: %q", body)
	}
	if strings.Contains(body, "ZmFpbGVkLXBhcnRpYWw=") || strings.Contains(body, "must stay upstream") {
		t.Fatalf("selected failed image attempt leaked downstream: %q", body)
	}
}

func TestForwardImagesTextFallbackFailsOverWithoutCoolingAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
	})
	// The no-output fallback owns one bounded failover even when generic
	// transport retries are disabled; it must not persist account/model state.
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	ApplyRuntimeSettings(nextRuntime)

	var calls atomic.Int32
	var mu sync.Mutex
	var tokens []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokens = append(tokens, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"Please try a different image prompt."}]}]}}`+"\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"created_at":1710000000,"output":[{"type":"image_generation_call","result":"`+tinyPNGBase64+`","output_format":"png"}]}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-no-output-failover-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
	})
	t.Cleanup(store.Stop)
	first := &auth.Account{DBID: 1, AccessToken: "image-token-1", PlanType: "plus", AccountID: "image-account-1"}
	second := &auth.Account{DBID: 2, AccessToken: "image-token-2", PlanType: "plus", AccountID: "image-account-2"}
	store.AddAccount(first)
	store.AddAccount(second)
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", false)

	if got := calls.Load(); got != 2 {
		t.Fatalf("upstream calls = %d, want 2; status=%d body=%s", got, recorder.Code, recorder.Body.String())
	}
	mu.Lock()
	gotTokens := append([]string(nil), tokens...)
	mu.Unlock()
	if len(gotTokens) != 2 || gotTokens[0] == gotTokens[1] {
		t.Fatalf("expected account failover, authorization sequence=%v", gotTokens)
	}
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), tinyPNGBase64) {
		t.Fatalf("failover result: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	cooled := first.ModelCooldownRemaining("gpt-image-2") > 0 || second.ModelCooldownRemaining("gpt-image-2") > 0
	if cooled {
		t.Fatal("plain-text image fallback must not cool either account/model pair")
	}
}

func TestImageCapabilityCooldownRequiresExplicitUpstreamEvidence(t *testing.T) {
	plainTextErr := classifyImageNoOutput("Try describing the scene in more detail.")
	if imageErrorNeedsModelCooldown(plainTextErr) {
		t.Fatal("plain-text fallback must not request a persistent model cooldown")
	}
	safetyErr := classifyImageNoOutput("Blocked by the content policy.")
	if imageErrorNeedsModelCooldown(safetyErr) {
		t.Fatal("content-policy refusal must not request a model cooldown")
	}

	structuredErr := newImageResponseFailedError([]byte(`{"type":"response.failed","response":{"error":{"code":"image_generation_unavailable","message":"image generation is unavailable"}}}`))
	if !imageErrorNeedsModelCooldown(structuredErr) {
		t.Fatal("structured image_generation_unavailable must request a model cooldown")
	}

	toolMissing := []byte(`{"error":{"message":"Tool choice 'image_generation' not found in 'tools' parameter.","param":"tool_choice","type":"invalid_request_error"}}`)
	if !isExplicitImageGenerationCapabilityLoss(toolMissing) {
		t.Fatal("explicit image_generation tool-missing error must be classified as capability loss")
	}
	if isExplicitImageGenerationCapabilityLoss([]byte(`{"error":{"message":"Invalid type for input[0].arguments"}}`)) {
		t.Fatal("generic invalid_request_error must not be classified as image capability loss")
	}
}

func TestForwardImagesExplicitToolMissingCoolsModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousResin := resinCfg.Load()
	t.Cleanup(func() { resinCfg.Store(previousResin) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"message":"Tool choice 'image_generation' not found in 'tools' parameter.","param":"tool_choice","type":"invalid_request_error"}}`)
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-capability-loss-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
	})
	t.Cleanup(store.Stop)
	account := &auth.Account{DBID: 1, AccessToken: "image-token", PlanType: "plus", AccountID: "image-account"}
	store.AddAccount(account)
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", false)

	if account.ModelCooldownRemaining("gpt-image-2") <= 0 {
		t.Fatal("explicit image_generation tool-missing error should cool the account/model pair")
	}
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
}

// TestForwardImagesEmptyTerminalRetriesSameAccountOnce 验证空终态会在同一账号上重试一次。
func TestForwardImagesEmptyTerminalRetriesSameAccountOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
	})
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{}
	ApplyRuntimeSettings(nextRuntime)

	var calls atomic.Int32
	var mu sync.Mutex
	var tokens []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokens = append(tokens, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"output":[]}}`+"\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"output":[{"type":"image_generation_call","result":"`+tinyPNGBase64+`","output_format":"png"}]}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-empty-retry-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0})
	t.Cleanup(store.Stop)
	account := &auth.Account{DBID: 1, AccessToken: "same-image-token", PlanType: "plus", AccountID: "same-image-account"}
	store.AddAccount(account)
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation","model":"gpt-image-2"}]}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", false)

	if calls.Load() != 2 || recorder.Code != http.StatusOK {
		t.Fatalf("same-account retry failed: calls=%d status=%d body=%s", calls.Load(), recorder.Code, recorder.Body.String())
	}
	mu.Lock()
	gotTokens := append([]string(nil), tokens...)
	mu.Unlock()
	if len(gotTokens) != 2 || gotTokens[0] != gotTokens[1] {
		t.Fatalf("empty terminal should retry the same account once: %v", gotTokens)
	}
	if account.ModelCooldownRemaining("gpt-image-2") > 0 {
		t.Fatal("empty terminal must not cool a healthy account")
	}
}

// TestForwardImagesInitialKeepaliveCommitsSSEFailure 验证 Images 首个保活提交 SSE 后，
// 本地失败会转换为协议错误事件。
func TestForwardImagesInitialKeepaliveCommitsSSEFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	previousKeepaliveInterval := continuousRetryKeepaliveInterval
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
		continuousRetryKeepaliveInterval = previousKeepaliveInterval
	})
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{
		Enabled:    true,
		ErrorCodes: []string{"selected_elsewhere"},
	}
	ApplyRuntimeSettings(nextRuntime)
	continuousRetryKeepaliveInterval = time.Millisecond

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTeapot)
		_, _ = fmt.Fprint(w, `{"error":{"code":"future_unselected","message":"stop now"}}`)
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-committed-error-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
	})
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "image-test-token", PlanType: "plus", AccountID: "image-test-account"})
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw a test image","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", true)

	body := recorder.Body.String()
	if recorder.Code != http.StatusOK || !strings.Contains(body, downstreamSSEKeepaliveComment) || !strings.Contains(body, `"type":"response.failed"`) || !strings.Contains(body, "stop now") {
		t.Fatalf("committed SSE error = status %d body %q", recorder.Code, body)
	}
}

func TestImageCollectorsRequireSuccessfulTerminalWhenRetryBuffering(t *testing.T) {
	upstream := `data: {"type":"response.output_item.done","item":{"type":"image_generation_call","result":"` + tinyPNGBase64 + `","output_format":"png"}}` + "\n\n"

	out, _, imageCount, _, err := collectImagesResponse(context.Background(), strings.NewReader(upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{})
	if err != nil || imageCount != 1 || !strings.Contains(string(out), tinyPNGBase64) {
		t.Fatalf("legacy collector fallback changed: count=%d err=%v out=%s", imageCount, err, out)
	}

	out, _, imageCount, _, err = collectImagesResponse(context.Background(), strings.NewReader(upstream), "b64_json", "gpt-image-2", nil, imageUpscalePlan{}, true)
	if err == nil || imageCount != 0 || len(out) != 0 || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("buffered collector accepted non-terminal attempt: count=%d err=%v out=%s", imageCount, err, out)
	}
}

func TestStreamImagesReplayLimitIsLocalTerminal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := `data: {"type":"response.image_generation_call.partial_image","partial_image_b64":"` + strings.Repeat("A", 256) + `","partial_image_index":0}` + "\n\n"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	flusher, _ := c.Writer.(http.Flusher)
	attempt := &continuousRetryStreamAttempt{
		replay:     newContinuousRetryReplayWithLimits(32, 128),
		downstream: c.Writer,
		flusher:    flusher,
	}
	t.Cleanup(func() { _ = attempt.Close() })

	handler := &Handler{}
	_, imageCount, _, _, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{}, attempt)
	if !errors.Is(err, errContinuousRetryReplayLimitExceeded) || !isImageStreamReplayError(err) {
		t.Fatalf("stream replay error = %v, want local replay limit error", err)
	}
	if imageCount != 0 || wroteImageOutput {
		t.Fatalf("image output = (count=%d, wrote=%t), want none", imageCount, wroteImageOutput)
	}
	generalRetries := 0
	catchAll := database.ContinuousRetryPolicy{Enabled: true, CatchAll: true}
	if shouldRetryImageStreamError(err, &generalRetries, 0, 0, maxImageAttempts, catchAll) {
		t.Fatal("local replay limit error must not trigger another upstream attempt")
	}
	if strings.Contains(recorder.Body.String(), strings.Repeat("A", 64)) {
		t.Fatalf("oversized private attempt leaked downstream: %q", recorder.Body.String())
	}
}

func TestShouldRetryImageStreamErrorDoesNotRetryOutputPolicyFailure(t *testing.T) {
	generalRetries := 0
	policy := database.ContinuousRetryPolicy{Enabled: true, CatchAll: true}
	if shouldRetryImageStreamError(promptfilter.ErrOutputBlocked, &generalRetries, 0, 0, maxImageAttempts, policy) {
		t.Fatal("output policy failure must terminate locally, not rotate accounts")
	}
	if generalRetries != 0 {
		t.Fatalf("generalRetries = %d, want 0", generalRetries)
	}
}

func handleImageRetryFixtureMetrics(w http.ResponseWriter, r *http.Request) bool {
	// Background metrics share the Resin endpoint but are not image attempts.
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/https/ab.chatgpt.com/otlp/v1/metrics") {
		return false
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}

func TestImageRetryFixtureMetricsIsolation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		method  string
		path    string
		handled bool
	}{
		{"metrics", http.MethodPost, "/fixture/https/ab.chatgpt.com/otlp/v1/metrics", true},
		{"image", http.MethodPost, "/fixture/https/chatgpt.com/backend-api/codex/responses", false},
		{"wrong_method", http.MethodGet, "/fixture/https/ab.chatgpt.com/otlp/v1/metrics", false},
		{"wrong_host", http.MethodPost, "/fixture/https/other.example/otlp/v1/metrics", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handled := handleImageRetryFixtureMetrics(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			if handled != tc.handled {
				t.Fatalf("handled = %v, want %v", handled, tc.handled)
			}
			if handled && recorder.Code != http.StatusNoContent {
				t.Fatalf("metrics status = %d, want 204", recorder.Code)
			}
		})
	}
}

func TestForwardImagesCatchAllRetriesBeyondOrdinaryAttemptCap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
	})
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{Enabled: true, CatchAll: true}
	ApplyRuntimeSettings(nextRuntime)

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleImageRetryFixtureMetrics(w, r) {
			return
		}
		attempt := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if attempt <= maxImageAttempts {
			_, _ = fmt.Fprint(w, `event: error`+"\n"+`data: {"type":"future_image_failure","error":{"message":"must stay upstream"}}`+"\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"created_at":1710000000,"output":[{"type":"image_generation_call","result":"`+tinyPNGBase64+`","output_format":"png"}]}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-catch-all-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0, MaxRateLimitRetries: 0,
	})
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "image-test-token", PlanType: "plus", AccountID: "image-test-account"})
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil).WithContext(requestCtx)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw a test image","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", false)

	if got := calls.Load(); got != maxImageAttempts+1 {
		t.Fatalf("upstream calls = %d, want %d failures followed by success", got, maxImageAttempts+1)
	}
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), tinyPNGBase64) {
		t.Fatalf("successful image response missing: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "must stay upstream") {
		t.Fatalf("intermediate image failure leaked downstream: %s", recorder.Body.String())
	}
}

func TestForwardImagesCatchAllDiscardsPartialImageFromFailedAttempt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousRuntime := CurrentRuntimeSettings()
	previousResin := resinCfg.Load()
	t.Cleanup(func() {
		ApplyRuntimeSettings(previousRuntime)
		resinCfg.Store(previousResin)
	})
	nextRuntime := previousRuntime
	nextRuntime.ContinuousRetryPolicy = database.ContinuousRetryPolicy{Enabled: true, CatchAll: true}
	ApplyRuntimeSettings(nextRuntime)

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleImageRetryFixtureMetrics(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `data: {"type":"response.image_generation_call.partial_image","partial_image_b64":"ZmFpbGVkLXBhcnRpYWw=","partial_image_index":0}`+"\n\n")
			_, _ = fmt.Fprint(w, `data: {"type":"response.failed","response":{"status":"failed","status_code":503,"error":{"code":"server_error","message":"must stay upstream"}}}`+"\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"created_at":1710000000,"output":[{"type":"image_generation_call","result":"`+tinyPNGBase64+`","output_format":"png"}]}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-replay-test"})

	store := auth.NewStore(nil, nil, &database.SystemSettings{
		MaxConcurrency: 1, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
	})
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "image-test-token", PlanType: "plus", AccountID: "image-test-account"})
	handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil).WithContext(requestCtx)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw a test image","tools":[{"type":"image_generation","model":"gpt-image-2"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", true)

	body := recorder.Body.String()
	if got := calls.Load(); got != 2 {
		t.Fatalf("upstream calls = %d, want 2; body=%q", got, body)
	}
	if !strings.Contains(body, tinyPNGBase64) || !strings.Contains(body, "image_generation.completed") {
		t.Fatalf("successful image replay missing: %q", body)
	}
	if strings.Contains(body, "ZmFpbGVkLXBhcnRpYWw=") || strings.Contains(body, "must stay upstream") {
		t.Fatalf("failed image attempt leaked downstream: %q", body)
	}
}

func TestForwardImagesResponseFailedCyberPolicyEntersUnifiedAuditAndCandidateQueue(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousResin := resinCfg.Load()
	t.Cleanup(func() { resinCfg.Store(previousResin) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, `data: {"type":"response.failed","response":{"error":{"code":"cyber_policy","message":"cyber security risk detected"}}}`+"\n\n")
	}))
	t.Cleanup(upstream.Close)
	SetResinConfig(&ResinConfig{BaseURL: upstream.URL, PlatformName: "image-cyber-test"})
	db, err := database.New("sqlite", filepath.Join(t.TempDir(), "images-cyber.db"))
	if err != nil {
		t.Fatalf("database.New(sqlite): %v", err)
	}
	defer db.Close()
	settings := &database.SystemSettings{
		MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4", MaxRetries: 0,
		PromptFilterEnabled: true, PromptFilterMode: promptfilter.ModeBlock, PromptFilterThreshold: 50,
		PromptFilterMaxTextLength: promptfilter.DefaultMaxTextLength, PromptFilterCustomPatterns: "[]", PromptFilterDisabledPatterns: "[]",
	}
	store := auth.NewStore(nil, nil, settings)
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "at-image", PlanType: "plus", AccountID: "acct-image"})
	handler := NewHandler(store, db, &config.Config{AllowAnonymousV1: true}, nil)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"prompt":"draw a harmless landscape"}`))
	evaluation := promptGuardEvaluation{
		Envelope: promptfilter.RequestEnvelope{
			Endpoint: "/v1/images/generations", Protocol: promptfilter.ProtocolResponses, ModelFamily: promptfilter.ModelFamilyOpenAI,
			Segments: []promptfilter.Segment{{Origin: promptfilter.OriginCurrentUser, Role: "user", Text: "draw a harmless landscape"}},
		},
		Decision: promptfilter.Decision{Action: promptfilter.ActionAllow},
		Verdict:  promptfilter.Verdict{Enabled: true, Action: promptfilter.ActionAllow},
	}
	handler.capturePromptRuleLearningEvidence(c, "/v1/images/generations", "gpt-image-2", evaluation)
	responsesBody := []byte(`{"model":"gpt-5.4","input":"draw a harmless landscape","tools":[{"type":"image_generation","model":"gpt-image-2","size":"1024x1024"}],"stream":true}`)
	handler.forwardImagesRequest(c, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", responsesBody, "", "b64_json", "image_generation", false)
	waitPromptFilterAuditIdle(t, db)
	incidents, incidentTotal, err := db.ListPromptPolicyIncidentsPage(context.Background(), database.PromptPolicyIncidentQuery{Page: 1, PageSize: 20})
	if err != nil || incidentTotal != 1 || len(incidents) != 1 || incidents[0].Endpoint != "/v1/images/generations" || incidents[0].Transport != "http" {
		t.Fatalf("image cyber_policy incident total=%d items=%#v err=%v", incidentTotal, incidents, err)
	}
	assertCyberUsageIncidentLinks(t, db, "/v1/images/generations")
	candidates, total, err := db.ListPromptRuleCandidates(context.Background(), database.PromptRuleCandidateQuery{Status: database.PromptRuleCandidateStatusPending})
	if err != nil || total != 1 || len(candidates) != 1 || candidates[0].Kind != database.PromptRuleCandidateKindEvidence {
		t.Fatalf("image candidate total=%d items=%#v err=%v", total, candidates, err)
	}
}

func TestBuildImageErrorUsageLogRecordsFailure(t *testing.T) {
	account := &auth.Account{DBID: 42, AccessToken: "token", PlanType: "plus"}
	readErr := fmt.Errorf("upstream image generation failed: server_error")
	usage := &UsageInfo{InputTokens: 12, OutputTokens: 3, TotalTokens: 15, PromptTokens: 12, CompletionTokens: 3}
	imageLogInfo := imageUsageLogInfo{Count: 1, Width: 1024, Height: 1024, Bytes: 2048, Format: "png", Size: "1024x1024"}

	logInput := buildImageErrorUsageLog(account, "/v1/images/generations", "gpt-image-2", "gpt-image-2", "gpt-image-2", "gpt-5.5", false, 1500, 1, true, readErr, usage, imageLogInfo)

	if logInput.AccountID != 42 {
		t.Fatalf("AccountID = %d, want 42", logInput.AccountID)
	}
	if logInput.StatusCode != http.StatusBadGateway {
		t.Fatalf("StatusCode = %d, want %d", logInput.StatusCode, http.StatusBadGateway)
	}
	if logInput.DurationMs != 1500 {
		t.Fatalf("DurationMs = %d, want 1500", logInput.DurationMs)
	}
	if !logInput.IsRetryAttempt || logInput.AttemptIndex != 2 {
		t.Fatalf("retry fields = (%v, %d), want (true, 2)", logInput.IsRetryAttempt, logInput.AttemptIndex)
	}
	if logInput.ErrorMessage == "" {
		t.Fatal("ErrorMessage is empty, want upstream failure detail")
	}
	if logInput.PromptTokens != 12 || logInput.CompletionTokens != 3 || logInput.TotalTokens != 15 {
		t.Fatalf("token fields = (%d, %d, %d), want (12, 3, 15)", logInput.PromptTokens, logInput.CompletionTokens, logInput.TotalTokens)
	}
	if logInput.ImageCount != 1 || logInput.ImageWidth != 1024 || logInput.ImageFormat != "png" {
		t.Fatalf("image fields = %#v, want count=1 width=1024 format=png", logInput)
	}
}

func TestStreamImagesResponseSendsConnectedComment(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := `data: {"type":"response.completed","response":{"created_at":1710000000,"usage":{"input_tokens":5,"output_tokens":9},"tool_usage":{"image_gen":{"images":1,"input_tokens":34,"output_tokens":1756}},"tools":[{"type":"image_generation","model":"gpt-image-2","output_format":"png","quality":"high","size":"1024x1024"}],"output":[{"type":"image_generation_call","result":"` + tinyPNGBase64 + `","revised_prompt":"draw a cat","output_format":"png"}]}}` + "\n\n"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	handler := &Handler{}

	usage, imageCount, _, imageLogInfo, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{})

	if err != nil {
		t.Fatalf("streamImagesResponse returned error: %v", err)
	}
	if imageCount != 1 {
		t.Fatalf("imageCount = %d, want 1", imageCount)
	}
	if !wroteImageOutput {
		t.Fatal("wroteImageOutput = false, want true after completed image event")
	}
	if usage == nil || usage.InputTokens != 34 || usage.OutputTokens != 1756 {
		t.Fatalf("usage = %#v, want image usage input=34 output=1756", usage)
	}
	if imageLogInfo.Count != 1 || imageLogInfo.Width != 1 || imageLogInfo.Height != 1 {
		t.Fatalf("imageLogInfo = %#v, want one 1x1 image", imageLogInfo)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	body := recorder.Body.String()
	if !strings.HasPrefix(body, imageStreamConnectedComment) {
		t.Fatalf("stream body should start with connected comment, got %q", body)
	}
	if !strings.Contains(body, "event: image_generation.completed\n") {
		t.Fatalf("stream body missing completed event: %q", body)
	}
}

func TestStreamImagesResponseKeepsPreOutputFailurePrivateForRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := `data: {"type":"response.failed","response":{"error":{"code":"server_error","message":"try another account"}}}` + "\n\n"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	handler := &Handler{}

	_, imageCount, _, _, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{})

	if err == nil {
		t.Fatal("streamImagesResponse returned nil error, want response.failed")
	}
	if imageCount != 0 || wroteImageOutput {
		t.Fatalf("image output = (count=%d, wrote=%t), want no committed image output", imageCount, wroteImageOutput)
	}
	body := recorder.Body.String()
	if !strings.HasPrefix(body, imageStreamConnectedComment) {
		t.Fatalf("stream body should retain its keepalive prefix, got %q", body)
	}
	if strings.Contains(body, "event: error\n") || strings.Contains(body, "try another account") {
		t.Fatalf("pre-output upstream failure leaked before retry decision: %q", body)
	}

	writeImageStreamErrorEvent(c, err)
	if !strings.Contains(recorder.Body.String(), "event: error\n") {
		t.Fatalf("final stream error was not deliverable after keepalive: %q", recorder.Body.String())
	}
}

func TestStreamImagesResponseDoesNotReplayAfterPartialImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := `data: {"type":"response.image_generation_call.partial_image","partial_image_b64":"` + tinyPNGBase64 + `","partial_image_index":0}` + "\n\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"server_error","message":"failed after partial output"}}}` + "\n\n"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	handler := &Handler{}

	_, _, _, _, wroteImageOutput, err := handler.streamImagesResponse(c, strings.NewReader(upstream), "b64_json", "image_generation", "gpt-image-2", time.Now(), imageUpscalePlan{})

	if err == nil {
		t.Fatal("streamImagesResponse returned nil error, want response.failed")
	}
	if !wroteImageOutput {
		t.Fatal("wroteImageOutput = false, want true after partial image event")
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "event: image_generation.partial_image\n") || !strings.Contains(body, "event: error\n") {
		t.Fatalf("partial output must be followed by an explicit terminal error, got %q", body)
	}
}

// TestNextImageAccountSkipsNonCodexAccounts 生图上游目前只有 Codex 官方账号支持:
// Grok/中转账号被调度到会对上游 401,还把自己误标 unauthorized(issue #477 实测发现)。
func TestNextImageAccountSkipsNonCodexAccounts(t *testing.T) {
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4"})
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "grok-token", UpstreamType: auth.UpstreamGrok, PlanType: "plus"})
	store.AddAccount(&auth.Account{DBID: 2, AccessToken: "codex-token", PlanType: "free"})
	handler := &Handler{store: store}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	// Grok 账号是 plus、Codex 账号只是 free:preferred 档也不许把 plus 的 Grok 号放进来。
	account, _ := handler.nextImageAccount(c, 0, nil, "gpt-image-2-2k", requestSessionIdentity{})
	if account == nil || account.DBID != 2 {
		t.Fatalf("nextImageAccount should pick the codex account, got %+v", account)
	}
	store.Release(account)

	// 池里只有 Grok 账号时宁可拿不到账号,也不能把生图请求派给 Grok。
	grokOnly := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4"})
	grokOnly.AddAccount(&auth.Account{DBID: 3, AccessToken: "grok-token", UpstreamType: auth.UpstreamGrok, PlanType: "plus"})
	handler = &Handler{store: grokOnly}
	if account, _ := handler.nextImageAccount(c, 0, nil, "gpt-image-2-2k", requestSessionIdentity{}); account != nil {
		t.Fatalf("nextImageAccount must not return a Grok account, got DBID=%d", account.DBID)
	}
}

// TestNextImageAccountHonorsNoAffinitySplit 生图也要守分流：无指纹的生图请求只能落到
// 分流组，带指纹的必须避开分流组——否则 store 层放宽了授权，生图流量会两个方向都走反。
func TestNextImageAccountHonorsNoAffinitySplit(t *testing.T) {
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, TestConcurrency: 1, TestModel: "gpt-5.4"})
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "primary-token", PlanType: "plus", GroupIDs: []int64{10}})
	store.AddAccount(&auth.Account{DBID: 2, AccessToken: "split-token", PlanType: "plus", GroupIDs: []int64{20}})
	handler := &Handler{store: store}

	newContext := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set(contextAPIKeyRow, &database.APIKeyRow{
			Limits: database.APIKeyLimits{NoAffinityGroupIDs: []int64{20}},
		})
		return c
	}

	noFingerprint, _ := handler.nextImageAccount(newContext(), 0, nil, "", requestSessionIdentity{})
	if noFingerprint == nil {
		t.Fatal("nextImageAccount returned nil for a request without a fingerprint")
	}
	defer store.Release(noFingerprint)
	if noFingerprint.DBID != 2 {
		t.Fatalf("request without a fingerprint picked account %d, want the split account 2", noFingerprint.DBID)
	}

	fingerprinted, _ := handler.nextImageAccount(newContext(), 0, nil, "", requestSessionIdentity{hasRequestFingerprint: true})
	if fingerprinted == nil {
		t.Fatal("nextImageAccount returned nil for a fingerprinted request")
	}
	defer store.Release(fingerprinted)
	if fingerprinted.DBID != 1 {
		t.Fatalf("fingerprinted request picked account %d, want the non-split account 1", fingerprinted.DBID)
	}
}

func TestImageUpscalePlanForRequestHonorsSuffixOnAnyImageModel(t *testing.T) {
	body := []byte(`{"tools":[{"type":"image_generation","size":"2560x1440"}]}`)
	tests := []struct {
		model string
		scale string
	}{
		{model: "gpt-image-2-2k", scale: imageproc.Upscale2K},
		{model: "gpt-image-2.5-flare-4k", scale: imageproc.Upscale4K},
		{model: "gpt-image-2.5-sunburst-2k", scale: imageproc.Upscale2K},
		{model: "gpt-image-2.5-flare", scale: ""},
		{model: "gpt-image-2.6-flare-4k", scale: imageproc.Upscale4K},
		{model: "gpt-image-2.6-sunburst-2k", scale: imageproc.Upscale2K},
		{model: "gpt-image-2.6-flare", scale: ""},
		{model: "gpt-image-2.6-4k", scale: imageproc.Upscale4K},
		{model: "gpt-image-2.6", scale: ""},
		{model: "gpt-image-2", scale: ""},
	}
	for _, test := range tests {
		plan := imageUpscalePlanForRequest(test.model, body)
		if plan.Scale != test.scale {
			t.Fatalf("imageUpscalePlanForRequest(%q).Scale = %q, want %q", test.model, plan.Scale, test.scale)
		}
		if test.scale != "" && plan.RequestedSize != "2560x1440" {
			t.Fatalf("imageUpscalePlanForRequest(%q).RequestedSize = %q, want 2560x1440", test.model, plan.RequestedSize)
		}
	}
}

func TestImagesMainModelEnvOverride(t *testing.T) {
	t.Setenv(imagesMainModelEnv, "")
	if got := imagesMainModel(); got != defaultImagesMainModel {
		t.Fatalf("imagesMainModel() = %q, want default %q", got, defaultImagesMainModel)
	}
	t.Setenv(imagesMainModelEnv, " gpt-5.5 ")
	if got := imagesMainModel(); got != "gpt-5.5" {
		t.Fatalf("imagesMainModel() with env = %q, want gpt-5.5", got)
	}
	body := buildImagesResponsesRequest("a cat", nil, []byte(`{"type":"image_generation","model":"gpt-image-2.5-flare"}`))
	if got := gjson.GetBytes(body, "model").String(); got != "gpt-5.5" {
		t.Fatalf("responses model = %q, want env override gpt-5.5", got)
	}
	candidates := imagesMainModelCandidates()
	if len(candidates) == 0 || candidates[0] != "gpt-5.5" {
		t.Fatalf("candidates = %v, want env override first", candidates)
	}
	for i := 1; i < len(candidates); i++ {
		if strings.EqualFold(candidates[i], "gpt-5.5") {
			t.Fatalf("candidates = %v, want env override deduplicated", candidates)
		}
	}
}

func TestNextImagesMainModelAfterUnsupported(t *testing.T) {
	t.Setenv(imagesMainModelEnv, "")
	body := buildImagesResponsesRequest("a cat", nil, []byte(`{"type":"image_generation","model":"gpt-image-2.5-flare"}`))
	unsupported := func(model string) []byte {
		return []byte(`{"detail":"The '` + model + `' model is not supported when using Codex with a ChatGPT account."}`)
	}

	// 拒绝的是驱动主模型:换下一个候选。
	tried := make(map[string]bool)
	next, ok := nextImagesMainModelAfterUnsupported(body, unsupported(defaultImagesMainModel), tried)
	if !ok || next != imagesMainModelFallbacks[0] {
		t.Fatalf("next = (%q, %v), want (%q, true)", next, ok, imagesMainModelFallbacks[0])
	}
	if !tried[strings.ToLower(defaultImagesMainModel)] {
		t.Fatalf("tried = %v, want rejected driver recorded", tried)
	}

	// 已试过的候选不再返回;候选耗尽后返回 false。
	rewritten, _ := sjson.SetBytes(body, "model", next)
	for range imagesMainModelFallbacks {
		var more bool
		next, more = nextImagesMainModelAfterUnsupported(rewritten, unsupported(next), tried)
		if !more {
			break
		}
		if tried[strings.ToLower(next)] {
			t.Fatalf("candidate %q returned twice", next)
		}
		rewritten, _ = sjson.SetBytes(rewritten, "model", next)
	}
	if _, more := nextImagesMainModelAfterUnsupported(rewritten, unsupported(gjson.GetBytes(rewritten, "model").String()), tried); more {
		t.Fatalf("expected candidates to be exhausted, tried=%v", tried)
	}

	// 拒绝的是生图模型或别的模型:不换驱动(交给既有的模型冷却逻辑)。
	if _, ok := nextImagesMainModelAfterUnsupported(body, unsupported("gpt-image-2.5-flare"), make(map[string]bool)); ok {
		t.Fatal("image model rejection must not trigger main-model fallback")
	}
	if _, ok := nextImagesMainModelAfterUnsupported(body, unsupported("gpt-5.4-mini"), make(map[string]bool)); ok {
		t.Fatal("rejection of a model that is not the current driver must not trigger fallback")
	}
	if _, ok := nextImagesMainModelAfterUnsupported(body, []byte(`{"detail":"Invalid size"}`), make(map[string]bool)); ok {
		t.Fatal("unrelated 400 must not trigger fallback")
	}
}
