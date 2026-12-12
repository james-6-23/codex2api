package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/codex2api/database"
	"golang.org/x/net/html"
)

var (
	openAIComponentPath = regexp.MustCompile(`^/_astro/pricing\.[\w-]+\.js(?:\?dpl=[\w-]+)?$`)
	openAIDataImport    = regexp.MustCompile(`\bimport\s*\{([^{};]+)\}\s*from\s*["'](\./pricing-data\.[\w-]+\.js(?:\?dpl=[\w-]+)?)["']`)
	openAIDataExport    = regexp.MustCompile(`\bexport\s*\{([^{};]+)\}`)
	openAIJSIdentifier  = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)
	openAILongBinding   = regexp.MustCompile(`longContextRows:\s*([A-Za-z_$][\w$]*)`)
	openAIJSKey         = regexp.MustCompile(`([{,])([A-Za-z_$][\w$]*):`)
	openAIJSFraction    = regexp.MustCompile(`:\.(\d+)`)
)

type openAIPriceData map[string]database.ModelPricingOverride

// supplementContext 获取当前页面引用的价格组件，读取其中明确发布的长上下文价。
func (prices openAIPriceData) supplementContext(ctx context.Context, client *http.Client, body []byte) error {
	asset := openAIPricingAsset(body)
	if asset == "" {
		return nil
	} // 普通 HTML 表格已包含全部列时无需组件。
	script, err := fetchOpenAIPricingAsset(ctx, client, asset)
	if err != nil {
		return err
	}
	rates, err := parseOpenAIContextData(ctx, client, string(script))
	if err != nil {
		return err
	}
	for tier, models := range rates {
		for model, rate := range models {
			price, exists := prices[model]
			if !exists || rate.Input <= 0 || rate.Output <= 0 {
				continue
			}
			if tier == "standard" {
				price.InputLong, price.CachedInputLong, price.OutputLong = rate.Input, rate.CachedInput, rate.Output
				price.LongContextThresholdTokens = openAIPricingLongContextThreshold
			} else if tier == "fast" {
				price.InputLongPriority, price.CachedInputLongPriority, price.OutputLongPriority = rate.Input, rate.CachedInput, rate.Output
			}
			prices[model] = price
		}
	}
	return nil
}

func openAIPricingAsset(body []byte) string {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return ""
	}
	asset := ""
	walkPricingHTML(doc, func(node *html.Node) bool {
		if pricingNodeAttribute(node, "component-export") == "TextTokenPricingTables" {
			candidate := pricingNodeAttribute(node, "component-url")
			if openAIComponentPath.MatchString(candidate) {
				asset = "https://developers.openai.com" + candidate
			}
		}
		return true
	})
	return asset
}

func fetchOpenAIPricingAsset(ctx context.Context, client *http.Client, asset string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, officialPricingTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", subscriptionsBrowserUserAgent)
	// 组件和数据模块都只能来自固定的官方目录，不能经重定向改为其他地址。
	assetClient := *client
	assetClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := assetClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "javascript") {
		return nil, fmt.Errorf("OpenAI 价格组件响应格式不符")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, officialPricingBodyLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body) > officialPricingBodyLimit {
		return nil, fmt.Errorf("OpenAI 价格组件大小不符")
	}
	return body, nil
}

// openAIJSBinding 读取命名导入或导出列表的原始标识符，例如从 "a as b" 的 b 找到 a。
func openAIJSBinding(bindings, name string) string {
	for _, item := range strings.Split(bindings, ",") {
		parts := strings.Fields(item)
		if len(parts) == 1 && parts[0] == name {
			return name
		}
		if len(parts) == 3 && parts[1] == "as" && parts[2] == name && openAIJSIdentifier.MatchString(parts[0]) {
			return parts[0]
		}
	}
	return ""
}

// parseOpenAIContextData 通过组件的 longContextRows 默认绑定定位数据，仅解码 JSON 子集，绝不执行 JS。
func parseOpenAIContextData(ctx context.Context, client *http.Client, script string) (map[string]map[string]database.ModelPricingOverride, error) {
	binding := openAILongBinding.FindStringSubmatch(script)
	if len(binding) != 2 {
		return nil, fmt.Errorf("OpenAI 长上下文组件结构已变化")
	}
	reference := regexp.MustCompile(`(?:^|[^\w$])` + regexp.QuoteMeta(binding[1]) + `\s*\?\?\s*([A-Za-z_$][\w$]*)\[[^]]+\]\s*\?\?\s*\{\}`).FindStringSubmatch(script)
	if len(reference) != 2 {
		return nil, fmt.Errorf("OpenAI 长上下文数据绑定缺失")
	}
	// 新版组件将数据拆到同目录的一个 pricing-data.*.js 中。只跟随选中符号
	// 的静态导入，并根据导出表反查变量名，避免误读同一文件内其他数据。
	name := reference[1]
	for _, imp := range openAIDataImport.FindAllStringSubmatch(script, -1) {
		exported := openAIJSBinding(imp[1], name)
		if exported == "" {
			continue
		}
		module, err := fetchOpenAIPricingAsset(ctx, client, "https://developers.openai.com/_astro/"+strings.TrimPrefix(imp[2], "./"))
		if err != nil {
			return nil, err
		}
		script = string(module)
		name = ""
		for _, exp := range openAIDataExport.FindAllStringSubmatch(script, -1) {
			if name = openAIJSBinding(exp[1], exported); name != "" {
				break
			}
		}
		if name == "" {
			return nil, fmt.Errorf("OpenAI 长上下文数据导出缺失")
		}
		break
	}
	declaration := regexp.MustCompile(`(?:^|[^\w$])` + regexp.QuoteMeta(name) + `\s*=\s*(\{)`).FindStringSubmatchIndex(script)
	if len(declaration) != 4 {
		return nil, fmt.Errorf("OpenAI 长上下文数据缺失")
	}
	object, err := openAIJSObject(script[declaration[2]:])
	if err != nil {
		return nil, err
	}
	object = openAIJSKey.ReplaceAllString(object, `${1}"${2}":`)
	object = openAIJSFraction.ReplaceAllString(object, `:0.${1}`)
	object = strings.ReplaceAll(object, "`-`", `"-"`)
	return decodeOpenAIContextRates(object)
}

func openAIJSObject(script string) (string, error) {
	depth := 0
	for i, char := range script {
		switch char {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 {
			return script[:i+1], nil
		}
	}
	return "", fmt.Errorf("OpenAI 长上下文数据不完整")
}

func decodeOpenAIContextRates(object string) (map[string]map[string]database.ModelPricingOverride, error) {
	var raw map[string]map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(object), &raw); err != nil {
		return nil, fmt.Errorf("OpenAI 长上下文数据格式不符: %w", err)
	}
	out := make(map[string]map[string]database.ModelPricingOverride)
	for _, tier := range []string{"standard", "fast"} {
		if len(raw[tier]) == 0 {
			return nil, fmt.Errorf("OpenAI 长上下文档位缺失: %s", tier)
		}
		out[tier] = make(map[string]database.ModelPricingOverride)
		for model, fields := range raw[tier] {
			price, err := decodeOpenAIContextRate(fields)
			if err != nil {
				return nil, err
			}
			out[tier][model] = price
		}
	}
	return out, nil
}

func decodeOpenAIContextRate(fields map[string]json.RawMessage) (database.ModelPricingOverride, error) {
	row := officialPricingRow{}
	for _, key := range []string{"input", "cachedInput", "output"} {
		value := strings.TrimSpace(string(fields[key]))
		if value == `"-"` {
			row[key] = "-"
		} else {
			row[key] = "$" + value
		}
	}
	price := database.ModelPricingOverride{Input: row.price("input"), CachedInput: row.price("cachedInput"), Output: row.price("output")}
	return price, validateSyncedPricing("", price, false)
}
