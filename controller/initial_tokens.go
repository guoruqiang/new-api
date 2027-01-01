package controller

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// These are the groups of the new account, not those of the administrator
// editing the policy. An empty group is always resolved at request time.
func initialTokenGroups(userGroup string) []string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	groups := service.GetUserUsableGroups(userGroup)
	for group := range groups {
		if group == "auto" {
			if len(service.GetUserAutoGroup(userGroup)) == 0 {
				delete(groups, group)
			}
			continue
		}
		if group == "" || !ratio_setting.ContainsGroupRatio(group) {
			delete(groups, group)
		}
	}
	return slices.Sorted(maps.Keys(groups))
}

func UpdateTokenLimits(c *gin.Context) {
	var request struct {
		MaxUserTokens int               `json:"max_user_tokens"`
		InitialTokens common.RawMessage `json:"initial_tokens"`
	}
	if common.DecodeJsonBody(c.Request.Body, &request) != nil || request.MaxUserTokens < 1 || len(request.InitialTokens) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	cfg, err := operation_setting.ParseInitialTokens(string(request.InitialTokens), request.MaxUserTokens)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if cfg.Enabled {
		groups := initialTokenGroups("default")
		for _, rule := range cfg.Rules {
			if rule.Group != "" && !slices.Contains(groups, rule.Group) {
				common.ApiErrorT(c, "Group {{group}} is unavailable to new users", map[string]any{"group": rule.Group})
				return
			}
		}
	}
	data, err := common.Marshal(cfg)
	if err != nil {
		common.ApiErrorT(c, "Invalid initial token configuration")
		return
	}
	saveTokenLimits(c, request.MaxUserTokens, string(data))
}

func saveTokenLimits(c *gin.Context, maxTokens int, initialTokens string) {
	if err := model.UpdateTokenLimits(maxTokens, initialTokens); err != nil {
		if msg, ok := errors.AsType[*common.Message](err); ok {
			common.ApiError(c, msg)
		} else {
			common.ApiErrorT(c, "Failed to update setting")
		}
		return
	}
	recordManageAudit(c, "option.update", map[string]any{"key": operation_setting.MaxUserTokensOption})
	if initialTokens != "" {
		recordManageAudit(c, "option.update", map[string]any{"key": operation_setting.InitialTokensOption})
	}
	common.ApiSuccess(c, nil)
}

// insertUserWithInitialTokens is called only in account creation transactions,
// never on login, account linking, or server setup.
func insertUserWithInitialTokens(c *gin.Context, tx *gorm.DB, user *model.User, inviterID int) error {
	if err := user.InsertWithTx(tx, inviterID); err != nil {
		return err
	}
	if user.Role != common.RoleCommonUser {
		return nil
	}
	settings := operation_setting.TokenSettingsSnapshot()
	cfg, err := operation_setting.ParseInitialTokens(settings.InitialTokens, settings.MaxUserTokens)
	if err != nil {
		common.SysError(common.LogText("skipped initial tokens for user %d: invalid configuration", user.Id))
		return nil
	}
	if !cfg.Enabled {
		return nil
	}
	groups := initialTokenGroups(user.Group)
	now := common.GetTimestamp()
	// Never include generated credentials in SQL diagnostics or API errors.
	db := tx.Session(&gorm.Session{Logger: logger.Discard})
	for _, rule := range cfg.Rules {
		if rule.Group != "" && !slices.Contains(groups, rule.Group) {
			common.SysLog(common.LogText("skipped initial tokens for user %d: group %q is unavailable", user.Id, rule.Group))
			continue
		}
		name := user.Username + "-" + rule.Group
		if rule.Group == "" {
			name = i18n.Translate(c.GetString(string(constant.ContextKeyLanguage)), i18n.MsgUserDefaultTokenName, map[string]any{"Username": user.Username})
		}
		tokens := make([]model.Token, rule.Count)
		for i := range tokens {
			key, err := common.GenerateKey()
			if err != nil {
				return common.NewMessage("Failed to generate default token")
			}
			suffix := ""
			if rule.Group != "" || rule.Count > 1 {
				suffix = fmt.Sprintf("-%d", i+1)
			}
			// Token edits enforce a 50-byte name limit. Preserve the sequence number.
			prefix := strings.ToValidUTF8(name[:min(len(name), 50-len(suffix))], "")
			tokens[i] = model.Token{
				UserId: user.Id, Key: key, Name: prefix + suffix, Group: rule.Group,
				CreatedTime: now, AccessedTime: now, ExpiredTime: -1,
				RemainQuota: 500000, UnlimitedQuota: true, AllowUserQuotaQuery: true,
			}
		}
		// Keep each insert within SQLite's parameter limit even for large rules.
		if err := db.CreateInBatches(&tokens, 50).Error; err != nil {
			return common.NewMessage("Failed to create default token")
		}
	}
	return nil
}
