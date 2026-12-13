package verifiers

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PluginMeta 描述设置页面展示的确定性 408 验算插件元数据。
type PluginMeta struct {
	PluginID string `json:"plugin_id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
}

// ListPlugins 返回全部内置 408 确定性验算插件的元数据列表。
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
		{
			PluginID: IEEE754FloatPluginID,
			Name:     IEEE754FloatPluginName,
			Enabled:  true,
		},
		{
			PluginID: PipelinePerfPluginID,
			Name:     PipelinePerfPluginName,
			Enabled:  true,
		},
		{
			PluginID: CacheSetAssocPluginID,
			Name:     CacheSetAssocPluginName,
			Enabled:  true,
		},
		{
			PluginID: MemoryExpansionPluginID,
			Name:     MemoryExpansionPluginName,
			Enabled:  true,
		},
	}
}

// Verify 按 pluginName 归一化后路由并执行对应的确定性验算器，返回 JSON 友好的报告映射。
func Verify(pluginName string, params map[string]any) (map[string]any, error) {
	normalized := strings.ToLower(strings.TrimSpace(pluginName))

	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("序列化验算参数失败：%w", err)
	}

	var report any
	switch normalized {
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
	case IEEE754FloatPluginID:
		req := defaultIEEE754FloatRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("IEEE 754 浮点数参数解析失败：%w", err)
		}
		report, err = VerifyIEEE754Float(req)
	case PipelinePerfPluginID:
		req := defaultPipelinePerfRequest()
		// 若调用方传入了 stage_delays_ns 但未显式传入 stages，则清零默认段数以自动按段延迟数组长度推导。
		if _, hasStages := params["stages"]; !hasStages {
			if _, hasDelays := params["stage_delays_ns"]; hasDelays {
				req.Stages = 0
			}
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("流水线性能参数解析失败：%w", err)
		}
		report, err = VerifyPipelinePerf(req)
	case CacheSetAssocPluginID:
		req := defaultCacheSetAssocRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Cache 组相联参数解析失败：%w", err)
		}
		report, err = VerifyCacheSetAssoc(req)
	case MemoryExpansionPluginID:
		req := defaultMemoryExpansionRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("主存扩展参数解析失败：%w", err)
		}
		report, err = VerifyMemoryExpansion(req)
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
