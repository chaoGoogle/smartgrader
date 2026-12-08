package verifiers

import (
	"encoding/json"
	"fmt"
)

// PluginMeta describes a deterministic 408 verifier plugin for the settings UI.
type PluginMeta struct {
	PluginID string `json:"plugin_id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
}

// ListPlugins returns metadata for all 4 built-in 408 deterministic verifier plugins.
func ListPlugins() []PluginMeta {
	return []PluginMeta{
		{
			PluginID: SignMagMulPluginID,
			Name:     SignMagMulPluginName,
			Enabled:  true,
		},
		{
			PluginID: BoothMulPluginID,
			Name:     BoothMulPluginName,
			Enabled:  true,
		},
		{
			PluginID: RestoringDivPluginID,
			Name:     RestoringDivPluginName,
			Enabled:  true,
		},
		{
			PluginID: CacheDirectMapPluginID,
			Name:     CacheDirectMapPluginName,
			Enabled:  true,
		},
	}
}

// Verify dispatches a verification request by pluginName and returns the JSON-ready report map.
func Verify(pluginName string, params map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("序列化验算参数失败：%w", err)
	}

	var report any
	switch pluginName {
	case SignMagMulPluginID:
		req := defaultSignMagMulRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("原码一位乘参数解析失败：%w", err)
		}
		report, err = VerifySignMagMul(req)
	case BoothMulPluginID:
		req := defaultBoothMulRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Booth 乘参数解析失败：%w", err)
		}
		report, err = VerifyBoothMul(req)
	case RestoringDivPluginID:
		req := defaultRestoringDivRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("原码除法参数解析失败：%w", err)
		}
		report, err = VerifyRestoringDiv(req)
	case CacheDirectMapPluginID:
		req := defaultCacheDirectMapRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Cache 直接映射参数解析失败：%w", err)
		}
		report, err = VerifyCacheDirectMap(req)
	default:
		return nil, fmt.Errorf("未注册的验算插件：%s", pluginName)
	}
	if err != nil {
		return nil, err
	}

	outBytes, err := json.Marshal(report)
	if err != nil {
		return nil, fmt.Errorf("序列化验算报告失败：%w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(outBytes, &out); err != nil {
		return nil, fmt.Errorf("转换验算报告失败：%w", err)
	}
	return out, nil
}
