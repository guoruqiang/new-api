package operation_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
)

// TokenSetting 令牌相关配置
type TokenSetting struct {
	MaxUserTokens int `json:"max_user_tokens"` // 每用户最大令牌数量
	// Empty only before the first explicit save. An explicit false must survive restarts.
	InitialTokens string `json:"initial_tokens"`
}

// 默认配置
var tokenSetting = TokenSetting{
	MaxUserTokens: 1000, // 默认每用户最多 1000 个令牌
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("token_setting", &tokenSetting)
}

// GetTokenSetting 获取令牌配置
func GetTokenSetting() *TokenSetting {
	return &tokenSetting
}

// GetMaxUserTokens 获取每用户最大令牌数量
func GetMaxUserTokens() int {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return GetTokenSetting().MaxUserTokens
}

const (
	MaxUserTokensOption      = "token_setting.max_user_tokens"
	InitialTokensOption      = "token_setting.initial_tokens"
	InitialTokenGroupsOption = "token_setting.initial_token_groups"
)

type InitialTokenRule struct {
	Group string `json:"group"`
	Count int    `json:"count"`
}

type InitialTokenConfig struct {
	Enabled bool               `json:"enabled"`
	Rules   []InitialTokenRule `json:"rules"`
}

// TokenSettingsSnapshot resolves the legacy environment default without persisting
// it. Only an unsaved policy follows subsequent changes to DefaultUseAutoGroup.
func TokenSettingsSnapshot() TokenSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	snapshot := tokenSetting
	if snapshot.InitialTokens == "" {
		group := ""
		if setting.DefaultUseAutoGroup {
			group = "auto"
		}
		data, _ := common.Marshal(InitialTokenConfig{
			Enabled: constant.GenerateDefaultToken,
			Rules:   []InitialTokenRule{{Group: group, Count: 1}},
		})
		snapshot.InitialTokens = string(data)
	}
	return snapshot
}

// ParseInitialTokens requires an explicit group even for follow-user rules.
// A missing or null group must never silently change a fixed group to inherited.
func ParseInitialTokens(raw string, maxTokens int) (InitialTokenConfig, error) {
	var fields map[string]common.RawMessage
	var rules []map[string]common.RawMessage
	var result InitialTokenConfig
	if common.UnmarshalJsonStr(raw, &fields) != nil || len(fields) != 2 ||
		common.GetJsonType(fields["enabled"]) != "boolean" || common.Unmarshal(fields["enabled"], &result.Enabled) != nil ||
		common.Unmarshal(fields["rules"], &rules) != nil || rules == nil {
		return InitialTokenConfig{}, common.NewMessage("Invalid initial token configuration")
	}
	if result.Enabled && len(rules) == 0 {
		return InitialTokenConfig{}, common.NewMessage("Add at least one initial token rule")
	}
	remaining := maxTokens
	seen := make(map[string]bool, len(rules))
	result.Rules = make([]InitialTokenRule, len(rules))
	for i, fields := range rules {
		rule := &result.Rules[i]
		if len(fields) != 2 || common.GetJsonType(fields["group"]) != "string" ||
			common.Unmarshal(fields["group"], &rule.Group) != nil || strings.TrimSpace(rule.Group) != rule.Group ||
			common.Unmarshal(fields["count"], &rule.Count) != nil || rule.Count < 1 {
			return InitialTokenConfig{}, common.NewMessage("Invalid initial token configuration")
		}
		if seen[rule.Group] {
			return InitialTokenConfig{}, common.NewMessage("Group name already exists")
		}
		seen[rule.Group] = true
		if result.Enabled {
			if rule.Count > remaining {
				return InitialTokenConfig{}, common.NewMessage("Initial tokens exceed the maximum tokens per user")
			}
			remaining -= rule.Count
		}
	}
	return result, nil
}
