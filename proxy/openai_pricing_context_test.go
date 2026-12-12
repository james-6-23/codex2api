package proxy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex2api/database"
)

type pricingAssetTransport func(*http.Request) (*http.Response, error)

func (f pricingAssetTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func pricingScriptResponse(js string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/javascript; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(js)),
	}
}

const pricingComponentBinding = "function table({longContextRows:l,tier:i}){return l??f[i]??{}}"

func TestOpenAIPricingLongContextAsset(t *testing.T) {
	const html = `<astro-island component-export="TextTokenPricingTables" component-url="/_astro/pricing.xy_1.js?dpl=dpl_check"></astro-island>`
	const rates = `{standard:{"gpt-6.3-astra":{input:16,cachedInput:.8,output:60}},fast:{"gpt-6.3-astra":{input:32,cachedInput:1.6,output:120}}}`
	for _, tc := range []struct {
		name, component, module string
	}{
		{"inline", "var f=" + rates + ";" + pricingComponentBinding, ""},
		{"split", `import{a as x}from"./pricing-data.unused.js";import{n as d,t as f}from"./pricing-data.ab-c.js?dpl=dpl_check";` + pricingComponentBinding,
			`var t={},r=` + rates + `;export{t as n,r as t};`},
		{"unaliased", `import { f } from './pricing-data.ab-c.js?dpl=dpl_check';` + pricingComponentBinding,
			`const f=` + rates + `;export { f };`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: pricingAssetTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				switch req.URL.String() {
				case "https://developers.openai.com/_astro/pricing.xy_1.js?dpl=dpl_check":
					return pricingScriptResponse(tc.component), nil
				case "https://developers.openai.com/_astro/pricing-data.ab-c.js?dpl=dpl_check":
					return pricingScriptResponse(tc.module), nil
				}
				t.Fatalf("unexpected asset %s", req.URL)
				return nil, nil
			})}
			prices := openAIPriceData{"gpt-6.3-astra": {Input: 8, Output: 40}}
			if err := prices.supplementContext(context.Background(), client, []byte(html)); err != nil {
				t.Fatal(err)
			}
			want := database.ModelPricingOverride{Input: 8, Output: 40, InputLong: 16, CachedInputLong: .8, OutputLong: 60, InputLongPriority: 32, CachedInputLongPriority: 1.6, OutputLongPriority: 120, LongContextThresholdTokens: 272000}
			wantRequests := 1
			if tc.module != "" {
				wantRequests++
			}
			if prices["gpt-6.3-astra"] != want || requests != wantRequests {
				t.Fatalf("prices=%+v requests=%d", prices, requests)
			}
		})
	}
}

func TestOpenAIPricingRestrictsAssets(t *testing.T) {
	for _, path := range []string{"//other.test/_astro/pricing.a.js", "/_astro/pricing.a/../other.js", "/_astro/pricing.a%2fother.js", "/_astro/pricing.a.js?url=other"} {
		body := []byte(`<astro-island component-export="TextTokenPricingTables" component-url="` + path + `"></astro-island>`)
		if got := openAIPricingAsset(body); got != "" {
			t.Fatalf("unexpected component URL %q", got)
		}
	}
	client := &http.Client{Transport: pricingAssetTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected module request %s", req.URL)
		return nil, nil
	})}
	for _, path := range []string{"//other.test/pricing-data.a.js", "https://other.test/_astro/pricing-data.a.js", "../pricing-data.a.js", "./pricing-data.a%2F.js", "./pricing-data.a.js?callback=x", "./other.a.js"} {
		component := `import{t as f}from"` + path + `";` + pricingComponentBinding
		if _, err := parseOpenAIContextData(context.Background(), client, component); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
}

func TestOpenAIPricingRejectsMissingExportAndRedirect(t *testing.T) {
	const component = `import{t as f}from"./pricing-data.a.js";` + pricingComponentBinding
	for _, redirect := range []bool{true, false} {
		client := &http.Client{Transport: pricingAssetTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != "https://developers.openai.com/_astro/pricing-data.a.js" {
				t.Fatalf("followed redirect: %s", req.URL)
			}
			resp := pricingScriptResponse("var r={};export{r as q}")
			if redirect {
				resp.StatusCode = http.StatusFound
				resp.Header.Set("Location", "https://other.test/asset.js")
			}
			return resp, nil
		})}
		if _, err := parseOpenAIContextData(context.Background(), client, component); err == nil {
			t.Fatal("accepted malformed module")
		}
	}
}
