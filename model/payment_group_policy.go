package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// NormalizeTopUpValueUSD counts purchased units, not the local checkout price.
func NormalizeTopUpValueUSD(topUp *TopUp) float64 {
	if topUp == nil {
		return 0
	}
	provider := topUp.PaymentProvider
	// Orders without a provider are legacy "ref_" wallet orders, resolved as in
	// creditedQuota, or subscription payments, which carry no units. Stripe
	// subscription payments have always counted by price.
	if provider == "" && (topUp.Amount == 0 || strings.HasPrefix(topUp.TradeNo, "ref_")) {
		provider = topUp.PaymentMethod
		if provider == "" {
			return 0
		}
	}
	units := float64(topUp.Amount)
	switch provider {
	case PaymentProviderStripe:
		units = topUp.Money
	case PaymentProviderCreem:
		if common.QuotaPerUnit <= 0 {
			return 0
		}
		units /= common.QuotaPerUnit
	default:
		if topUp.FractionalUnits != nil {
			units = *topUp.FractionalUnits
		}
	}
	if !(units > 0) || math.IsInf(units, 0) {
		return 0
	}
	return units
}

func buildPaymentAutoSwitchGroupChainSet(paymentSetting *operation_setting.PaymentSetting) map[string]struct{} {
	if paymentSetting == nil {
		paymentSetting = operation_setting.GetPaymentSetting()
	}
	chainGroups := make(map[string]struct{}, len(paymentSetting.AutoSwitchGroupRules)+1)
	chainGroups[operation_setting.NormalizePaymentAutoSwitchGroupBaseGroup(paymentSetting.AutoSwitchGroupBaseGroup)] = struct{}{}
	for _, rule := range paymentSetting.AutoSwitchGroupRules {
		group := strings.TrimSpace(rule.Group)
		if group != "" {
			chainGroups[group] = struct{}{}
		}
	}
	return chainGroups
}

func getPaymentAutoSwitchGroupChainSet() map[string]struct{} {
	return buildPaymentAutoSwitchGroupChainSet(operation_setting.GetPaymentSetting())
}

func isPaymentAutoSwitchGroupChainMember(group string, chainGroups map[string]struct{}) bool {
	_, ok := chainGroups[strings.TrimSpace(group)]
	return ok
}

func getPaymentAutoSwitchGroupTopUpCutoffTime() int64 {
	paymentSetting := operation_setting.GetPaymentSetting()
	if !paymentSetting.AutoSwitchGroupOnlyNewTopups || paymentSetting.AutoSwitchGroupEnabledFrom <= 0 {
		return 0
	}
	return paymentSetting.AutoSwitchGroupEnabledFrom
}

func GetUserSuccessfulTopupTotalUSDTx(tx *gorm.DB, userId int) (float64, error) {
	if tx == nil {
		return 0, errors.New("tx is nil")
	}
	if userId <= 0 {
		return 0, errors.New("invalid user id")
	}
	query := tx.Model(&TopUp{}).
		Select("amount", "fractional_units", "money", "payment_provider", "payment_method", "trade_no").
		Where("user_id = ? AND status = ?", userId, common.TopUpStatusSuccess)
	if cutoffTime := getPaymentAutoSwitchGroupTopUpCutoffTime(); cutoffTime > 0 {
		query = query.Where("complete_time >= ?", cutoffTime)
	}

	var topUps []TopUp
	if err := query.Find(&topUps).Error; err != nil {
		return 0, err
	}
	// Sum decimal units before comparing with the configured group threshold.
	totalUSD := decimal.Zero
	for i := range topUps {
		totalUSD = totalUSD.Add(decimal.NewFromFloat(NormalizeTopUpValueUSD(&topUps[i])))
	}
	return totalUSD.InexactFloat64(), nil
}

func matchPaymentAutoSwitchGroupRule(totalTopUpUSD float64, rules []operation_setting.PaymentAutoSwitchGroupRule) string {
	if totalTopUpUSD <= 0 || len(rules) == 0 {
		return ""
	}
	matchedThreshold := 0.0
	matchedGroup := ""
	for _, rule := range rules {
		group := strings.TrimSpace(rule.Group)
		if group == "" || rule.ThresholdUSD <= 0 || rule.ThresholdUSD > totalTopUpUSD {
			continue
		}
		if rule.ThresholdUSD > matchedThreshold {
			matchedThreshold = rule.ThresholdUSD
			matchedGroup = group
		}
	}
	return matchedGroup
}

func getTopUpAutoSwitchTargetGroupTx(tx *gorm.DB, userId int) (string, error) {
	paymentSetting := operation_setting.GetPaymentSetting()
	if !paymentSetting.AutoSwitchGroupEnabled {
		return "", nil
	}
	totalTopUpUSD, err := GetUserSuccessfulTopupTotalUSDTx(tx, userId)
	if err != nil {
		return "", err
	}
	return matchPaymentAutoSwitchGroupRule(totalTopUpUSD, paymentSetting.AutoSwitchGroupRules), nil
}

func getUserGroupForUpdateTx(tx *gorm.DB, userId int) (string, error) {
	if tx == nil {
		return "", errors.New("tx is nil")
	}
	if userId <= 0 {
		return "", errors.New("invalid user id")
	}
	var group string
	query := lockForUpdate(tx).Model(&User{}).Where("id = ?", userId).Select(commonGroupCol)
	if err := query.Find(&group).Error; err != nil {
		return "", err
	}
	return strings.TrimSpace(group), nil
}

func updateUserGroupTx(tx *gorm.DB, userId int, targetGroup string) error {
	targetGroup = strings.TrimSpace(targetGroup)
	if targetGroup == "" {
		return nil
	}
	return tx.Model(&User{}).Where("id = ?", userId).Update("group", targetGroup).Error
}

func getActiveSubscriptionUpgradeGroupTx(tx *gorm.DB, userId int, now int64, excludedSubscriptionId int) (string, error) {
	var activeSub UserSubscription
	query := tx.Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group <> ''", userId, "active", now)
	if excludedSubscriptionId > 0 {
		query = query.Where("id <> ?", excludedSubscriptionId)
	}
	result := query.Order("end_time desc, id desc").Limit(1).Find(&activeSub)
	if result.Error != nil || result.RowsAffected == 0 {
		return "", result.Error
	}
	return strings.TrimSpace(activeSub.UpgradeGroup), nil
}

func resolveUserEffectiveGroupTx(tx *gorm.DB, userId int, now int64, fallbackGroup string, excludedSubscriptionId int) (string, error) {
	activeUpgradeGroup, err := getActiveSubscriptionUpgradeGroupTx(tx, userId, now, excludedSubscriptionId)
	if err != nil {
		return "", err
	}
	if activeUpgradeGroup != "" {
		return activeUpgradeGroup, nil
	}
	fallbackGroup = strings.TrimSpace(fallbackGroup)
	chainGroups := getPaymentAutoSwitchGroupChainSet()
	if isPaymentAutoSwitchGroupChainMember(fallbackGroup, chainGroups) {
		topUpGroup, err := getTopUpAutoSwitchTargetGroupTx(tx, userId)
		if err != nil {
			return "", err
		}
		if topUpGroup != "" {
			return topUpGroup, nil
		}
	}
	return fallbackGroup, nil
}

func applyTopUpAutoSwitchGroupTx(tx *gorm.DB, userId int) (string, error) {
	paymentSetting := operation_setting.GetPaymentSetting()
	if !paymentSetting.AutoSwitchGroupEnabled {
		return "", nil
	}
	currentGroup, err := getUserGroupForUpdateTx(tx, userId)
	if err != nil {
		return "", err
	}
	activeUpgradeGroup, err := getActiveSubscriptionUpgradeGroupTx(tx, userId, getDBTimestamp(tx), 0)
	if err != nil {
		return "", err
	}
	if activeUpgradeGroup != "" {
		if currentGroup == activeUpgradeGroup {
			return "", nil
		}
		if err := updateUserGroupTx(tx, userId, activeUpgradeGroup); err != nil {
			return "", err
		}
		return activeUpgradeGroup, nil
	}
	chainGroups := buildPaymentAutoSwitchGroupChainSet(paymentSetting)
	if !isPaymentAutoSwitchGroupChainMember(currentGroup, chainGroups) {
		return "", nil
	}
	targetGroup, err := getTopUpAutoSwitchTargetGroupTx(tx, userId)
	if err != nil || targetGroup == "" || targetGroup == currentGroup {
		return "", err
	}
	if err := updateUserGroupTx(tx, userId, targetGroup); err != nil {
		return "", err
	}
	return targetGroup, nil
}

func ApplyTopUpAutoSwitchGroup(userId int) (string, error) {
	var switchedGroup string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		switchedGroup, err = applyTopUpAutoSwitchGroupTx(tx, userId)
		return err
	})
	if err != nil {
		return "", err
	}
	if switchedGroup != "" {
		refreshTopUpAutoSwitchUserGroupCache(userId)
	}
	return switchedGroup, nil
}

func refreshTopUpAutoSwitchUserGroupCache(userId int) {
	if err := RefreshUserGroupCache(userId); err != nil {
		common.SysError(fmt.Sprintf("failed to refresh user group cache after top-up auto-switch for user %d: %v", userId, err))
	}
}
