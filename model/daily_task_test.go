package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// 日常任务赠送 Token —— 回归测试
//
// 这些用例只使用 SQLite 内存库，进程退出即销毁，绝不连接生产库。
// ---------------------------------------------------------------------------

// setupDailyTaskTestDB 准备独立的内存库并迁移日常任务相关表。
func setupDailyTaskTestDB(t *testing.T) {
	t.Helper()
	previousDB, previousLogDB := DB, LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousSetting := *operation_setting.GetDailyTaskSetting()

	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	DB, LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(
		&User{}, &UserSubscription{}, &Log{},
		&DailyTaskDefinition{}, &DailyTaskTier{}, &DailyTaskUsage{}, &DailyTaskModelUsage{},
		&DailyTaskProgress{}, &DailyTaskGrant{}, &DailyTaskBudget{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// 发放事务内部还会通过全局 DB 读一次任务定义（不走 tx），所以连接数必须 > 1，
	// 否则事务占满唯一连接后会自锁死。
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		*operation_setting.GetDailyTaskSetting() = previousSetting
		_ = sqlDB.Close()
	})
}

// enableDailyTaskForTest 打开总开关并关闭百分比灰度（即全量开放）。
func enableDailyTaskForTest(t *testing.T) {
	t.Helper()
	setting := operation_setting.GetDailyTaskSetting()
	setting.Enabled = true
	setting.GrayEnabled = false
	setting.GrayPercent = 0
	setting.WhitelistUsers = nil
}

// createDailyTaskTestUser 建一个普通用户。
func createDailyTaskTestUser(t *testing.T, username string) *User {
	t.Helper()
	user := &User{
		Username:    username,
		Password:    "test-password-hash",
		DisplayName: username,
		Email:       username + "@example.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		// aff_code 有唯一索引，多个用户必须用不同值，否则插入冲突
		AffCode: "aff-" + username,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

// TestDailyTaskOnceGrantOccupiesBusinessDateDailyBudget 锁定一次性任务的额度计量口径。
//
// 一次性任务（完善资料）的幂等周期是终身，但额度必须占用「发放当天的业务日」日线。
// 若按任务周期另开 "once" 桶，后台「当日已发放」会漏掉这部分，与流水总额对不上账。
func TestDailyTaskOnceGrantOccupiesBusinessDateDailyBudget(t *testing.T) {
	setupDailyTaskTestDB(t)
	enableDailyTaskForTest(t)
	require.NoError(t, InitDailyTaskDefinitions())

	user := createDailyTaskTestUser(t, "once-grant-user")
	tiers, err := GetDailyTaskTiers(DailyTaskIdProfile)
	require.NoError(t, err)
	require.Len(t, tiers, 1)

	coefficients, err := GetDailyTaskCoefficients(user.Id)
	require.NoError(t, err)

	businessDate := common.GetBusinessDate(time.Now())
	res, err := GrantDailyTaskTier(user.Id, DailyTaskIdProfile, dailyTaskOncePeriod, tiers[0], tiers[0].Amount, coefficients, 0)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Skipped)
	assert.Equal(t, 8000, res.Amount)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.EqualValues(t, 8000, updated.Quota)

	// 个人日顶与全局日线都按发放当天的业务日计量
	assert.Equal(t, 8000, GetDailyTaskBudgetUsed(DailyTaskScopeUserDaily, fmt.Sprintf("%d:%s", user.Id, businessDate)))
	assert.Equal(t, 8000, GetDailyTaskBudgetUsed(DailyTaskScopeGlobalDaily, businessDate))

	// 不得出现 "once" 伪周期桶
	var onceRows int64
	require.NoError(t, DB.Model(&DailyTaskBudget{}).Where("period = ?", dailyTaskOncePeriod).Count(&onceRows).Error)
	assert.EqualValues(t, 0, onceRows)
}

// TestDailyTaskGrantIsIdempotent 同一档位重复发放不会二次到账、也不会重复占用预算。
func TestDailyTaskGrantIsIdempotent(t *testing.T) {
	setupDailyTaskTestDB(t)
	enableDailyTaskForTest(t)
	require.NoError(t, InitDailyTaskDefinitions())

	user := createDailyTaskTestUser(t, "idempotent-user")
	tiers, err := GetDailyTaskTiers(DailyTaskIdProfile)
	require.NoError(t, err)
	require.Len(t, tiers, 1)

	coefficients, err := GetDailyTaskCoefficients(user.Id)
	require.NoError(t, err)

	businessDate := common.GetBusinessDate(time.Now())
	first, err := GrantDailyTaskTier(user.Id, DailyTaskIdProfile, dailyTaskOncePeriod, tiers[0], tiers[0].Amount, coefficients, 0)
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.False(t, first.Skipped)

	second, err := GrantDailyTaskTier(user.Id, DailyTaskIdProfile, dailyTaskOncePeriod, tiers[0], tiers[0].Amount, coefficients, 0)
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.True(t, second.Skipped)
	assert.Equal(t, "already granted", second.Reason)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.EqualValues(t, 8000, updated.Quota)

	assert.Equal(t, 8000, GetDailyTaskBudgetUsed(DailyTaskScopeUserDaily, fmt.Sprintf("%d:%s", user.Id, businessDate)))
	assert.Equal(t, 8000, GetDailyTaskBudgetUsed(DailyTaskScopeGlobalDaily, businessDate))

	var grantCount int64
	require.NoError(t, DB.Model(&DailyTaskGrant{}).Count(&grantCount).Error)
	assert.EqualValues(t, 1, grantCount)
}

// TestDailyTaskInviteRewardUsesIsolatedBudgetAndSupportsRevoke 验证 T13 的独立预算线与退款追回。
func TestDailyTaskInviteRewardUsesIsolatedBudgetAndSupportsRevoke(t *testing.T) {
	setupDailyTaskTestDB(t)
	enableDailyTaskForTest(t)
	require.NoError(t, InitDailyTaskDefinitions())

	inviter := createDailyTaskTestUser(t, "inviter-user")
	invited := createDailyTaskTestUser(t, "invited-user")

	res, err := GrantDailyTaskInviteReward(inviter.Id, invited.Id)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Skipped)
	assert.Equal(t, 25000, res.Amount)

	businessDate := common.GetBusinessDate(time.Now())
	businessMonth := common.GetBusinessMonth(time.Now())

	// T13 走独立预算线：不占个人日顶 / 月顶，也不占全局日 / 月熔断线
	assert.Equal(t, 25000, GetDailyTaskBudgetUsed(DailyTaskScopeT13Monthly, businessMonth))
	assert.Equal(t, 0, GetDailyTaskBudgetUsed(DailyTaskScopeUserDaily, fmt.Sprintf("%d:%s", inviter.Id, businessDate)))
	assert.Equal(t, 0, GetDailyTaskBudgetUsed(DailyTaskScopeUserMonthly, fmt.Sprintf("%d:%s", inviter.Id, businessMonth)))
	assert.Equal(t, 0, GetDailyTaskBudgetUsed(DailyTaskScopeGlobalDaily, businessDate))
	assert.Equal(t, 0, GetDailyTaskBudgetUsed(DailyTaskScopeGlobalMonthly, businessMonth))

	var updated User
	require.NoError(t, DB.First(&updated, inviter.Id).Error)
	assert.EqualValues(t, 25000, updated.Quota)

	// 同一被邀请人重复触发不二次发放
	again, err := GrantDailyTaskInviteReward(inviter.Id, invited.Id)
	require.NoError(t, err)
	require.NotNil(t, again)
	assert.True(t, again.Skipped)

	// 退款追回：扣余额、标记追回、退回独立预算线，流水保留
	require.NoError(t, RevokeDailyTaskInviteReward(inviter.Id, invited.Id))
	require.NoError(t, DB.First(&updated, inviter.Id).Error)
	assert.EqualValues(t, 0, updated.Quota)

	var grants []DailyTaskGrant
	require.NoError(t, DB.Where("user_id = ? AND task_id = ?", inviter.Id, DailyTaskIdInvite).Find(&grants).Error)
	require.Len(t, grants, 1)
	assert.True(t, grants[0].Revoked)
	assert.Equal(t, "invite refunded", grants[0].RevokeReason)
	assert.Equal(t, 0, GetDailyTaskBudgetUsed(DailyTaskScopeT13Monthly, businessMonth))
}
