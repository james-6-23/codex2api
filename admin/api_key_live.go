package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/codex2api/database"
)

// 接受空请求体创建默认 Key，但不允许格式错误或多段 JSON 绕过局部限制。
func decodeAPIKeyMutation[T any](r *http.Request) (*T, error) {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req *T
	err := dec.Decode(&req)
	if r.Method == http.MethodPost && err == io.EOF && r.ContentLength == 0 {
		return new(T), nil
	}
	if err != nil || req == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("请求格式错误")
	}
	return req, nil
}

type apiKeyLimitsInput struct {
	database.APIKeyLimits
	set          bool
	allowLiveSet bool
	ipAllowOnly  bool
}

func (in *apiKeyLimitsInput) UnmarshalJSON(data []byte) error {
	if in.set || bytes.Equal(data, []byte("null")) {
		return errors.New("limits 必须是对象，且只能指定一次")
	}
	var fields struct {
		database.APIKeyLimits
		IPAllow   database.APIKeyIPAllowInput `json:"ip_allow"`
		AllowLive *bool                       `json:"allow_live"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fields); err != nil {
		return err
	}
	in.set = true
	in.APIKeyLimits = fields.APIKeyLimits
	// 显式 [] 才清空白名单，省略时向数据库传 nil，由事务保留最新值。
	in.IPAllow = fields.IPAllow
	if in.IPAllow != nil {
		// 其他字段即使显式传入零值，仍按完整 limits 更新。
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err != nil {
			return err
		}
		in.ipAllowOnly = len(keys) == 1
	}
	if fields.AllowLive != nil {
		in.allowLiveSet = true
		in.AllowLive = *fields.AllowLive
	}
	return nil
}

// 创建时区分未配置和显式关闭；编辑仍使用已有的完整 limits 语义。
func (in apiKeyLimitsInput) withDefaults() database.APIKeyLimits {
	limits := in.APIKeyLimits
	if !in.allowLiveSet {
		channel := limits.ResolveUpstreamChannel()
		limits.AllowLive = channel == database.UpstreamChannelAuto || channel == database.UpstreamChannelCodex
	}
	return limits
}
