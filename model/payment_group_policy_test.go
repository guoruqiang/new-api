package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestApplyTopUpAutoSwitchGroupUsesSuccessfulCumulativeTopUps(t *testing.T) {
	previousDB := DB
	previousType := common.MainDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousPaymentSetting := *operation_setting.GetPaymentSetting()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}, &TopUp{}, &UserSubscription{}))
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.AutoSwitchGroupEnabled = true
	paymentSetting.AutoSwitchGroupOnlyNewTopups = false
	paymentSetting.AutoSwitchGroupEnabledFrom = 0
	paymentSetting.AutoSwitchGroupBaseGroup = "default"
	paymentSetting.AutoSwitchGroupRules = []operation_setting.PaymentAutoSwitchGroupRule{
		{ThresholdUSD: 50, Group: "vip"},
		{ThresholdUSD: 100, Group: "premium"},
	}
	t.Cleanup(func() {
		*operation_setting.GetPaymentSetting() = previousPaymentSetting
		common.RedisEnabled = previousRedisEnabled
		DB = previousDB
		common.SetMainDatabaseType(previousType)
	})

	user := User{Username: "topup-switch-user", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          user.Id,
		Amount:          60,
		PaymentMethod:   "epay",
		PaymentProvider: PaymentProviderEpay,
		TradeNo:         "topup-switch-trade",
		Status:          common.TopUpStatusSuccess,
		CompleteTime:    common.GetTimestamp(),
	}).Error)

	switchedGroup, err := ApplyTopUpAutoSwitchGroup(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "vip", switchedGroup)
	require.NoError(t, DB.First(&user, user.Id).Error)
	assert.Equal(t, "vip", user.Group)
}

func TestSuccessfulTopupTotalUsesWalletUnits(t *testing.T) {
	setupTopUpGroupCompletion(t)
	now := common.GetTimestamp()
	for i, tc := range []struct {
		name  string
		order TopUp
		want  float64
	}{
		{"stripe-credit-not-checkout", TopUp{TradeNo: "stripe_wallet", PaymentProvider: PaymentProviderStripe, Money: 1.25, CheckoutMoney: new(8.75)}, 1.25},
		{"stripe-subscription-price", TopUp{TradeNo: "stripe_subscription", PaymentMethod: PaymentMethodStripe, Money: 50}, 50},
		{"other-subscription-without-units", TopUp{TradeNo: "USR3NOsub", PaymentMethod: "alipay", Money: 50}, 0},
		{"legacy-stripe", TopUp{TradeNo: "ref_stripe", PaymentMethod: PaymentMethodStripe, Amount: 2, Money: 3.5}, 3.5},
		{"legacy-creem", TopUp{TradeNo: "ref_creem", PaymentMethod: PaymentMethodCreem, Amount: 2500, Money: 7}, 2.5},
		{"ambiguous-legacy-order", TopUp{TradeNo: "ref_unknown", Amount: 50000}, 0},
		{"legacy-epay", TopUp{TradeNo: "USR1NOstripe", PaymentMethod: PaymentMethodStripe, Amount: 2, Money: 14}, 2},
		{"epay-method-alias", TopUp{TradeNo: "USR2NOcreem", PaymentProvider: PaymentProviderEpay, PaymentMethod: PaymentMethodCreem, FractionalUnits: new(1.5), Money: 9}, 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order := tc.order
			order.UserId = i + 1
			order.Status = common.TopUpStatusSuccess
			order.CompleteTime = now
			require.NoError(t, DB.Create(&order).Error)
			total, err := GetUserSuccessfulTopupTotalUSDTx(DB, order.UserId)
			require.NoError(t, err)
			assert.Equal(t, tc.want, total)
		})
	}
}

func TestFractionalTopUpsReachExactGroupThreshold(t *testing.T) {
	setupTopUpGroupCompletion(t)
	operation_setting.GetPaymentSetting().AutoSwitchGroupRules[0].ThresholdUSD = 2.6
	user := User{Username: "decimal-threshold", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	now := common.GetTimestamp()
	require.NoError(t, DB.Create(&[]TopUp{
		{UserId: user.Id, TradeNo: "waffo", PaymentProvider: PaymentProviderWaffo, FractionalUnits: new(1.2), Status: common.TopUpStatusSuccess, CompleteTime: now},
		{UserId: user.Id, TradeNo: "pancake", PaymentProvider: PaymentProviderWaffoPancake, FractionalUnits: new(1.4), Status: common.TopUpStatusSuccess, CompleteTime: now},
	}).Error)
	group, err := ApplyTopUpAutoSwitchGroup(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "vip", group)
}

func TestTopUpKeepsGroupReachedWithStripeSubscription(t *testing.T) {
	setupTopUpGroupCompletion(t)
	setting := operation_setting.GetPaymentSetting()
	setting.AutoSwitchGroupRules = append(setting.AutoSwitchGroupRules, operation_setting.PaymentAutoSwitchGroupRule{ThresholdUSD: 100, Group: "premium"})
	user := User{Username: "stripe-subscriber", Group: "premium", Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, upsertSubscriptionTopUpTx(DB, &SubscriptionOrder{
		UserId: user.Id, TradeNo: "stripe_plan", PaymentMethod: PaymentMethodStripe, Money: 50,
	}))
	order := TopUp{
		UserId: user.Id, Amount: 60, TradeNo: "wallet-order", PaymentMethod: "alipay",
		PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending,
	}
	require.NoError(t, DB.Create(&order).Error)
	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, DB.First(&user, user.Id).Error)
	assert.Equal(t, "premium", user.Group)
}
