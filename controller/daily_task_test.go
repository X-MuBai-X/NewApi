package controller

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupDailyTaskControllerTest 在安全用例的测试库之上补齐日常任务相关表。
func setupDailyTaskControllerTest(t *testing.T) (*model.User, service.AuthIdentity) {
	t.Helper()
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(
		&model.DailyTaskDefinition{}, &model.DailyTaskTier{}, &model.DailyTaskUsage{},
		&model.DailyTaskModelUsage{}, &model.DailyTaskProgress{}, &model.DailyTaskGrant{},
		&model.DailyTaskBudget{}, &model.UserSubscription{}, &model.Checkin{},
	))
	// 发放流水会写日志表，日志库在安全用例里是独立的连接
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	// 安全用例的清理只关闭了主库连接，日志库连接仍然打开，
	// Windows 上会导致 TempDir 删除 audit.db 失败（既有安全用例同样如此）。
	// 这里补一次关闭：本清理在安全用例的清理之后注册，因此先执行。
	t.Cleanup(func() {
		if sqlDB, err := model.LOG_DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, model.InitDailyTaskDefinitions())

	previous := *operation_setting.GetDailyTaskSetting()
	setting := operation_setting.GetDailyTaskSetting()
	setting.Enabled = true
	setting.GrayEnabled = false
	setting.GrayPercent = 0
	setting.WhitelistUsers = nil
	t.Cleanup(func() { *operation_setting.GetDailyTaskSetting() = previous })
	return user, identity
}

// waitDailyTaskGrant 等待异步钩子把 T12 发完。
//
// 发放钩子走 gopool 异步执行，最后一步是写一条系统日志；
// 因此"日志行出现"就等价于钩子已经跑完，测试可以安全收尾（不会在 DB 关闭后还在写）。
func waitDailyTaskGrant(t *testing.T, userId int, taskId string) []model.DailyTaskGrant {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var grants []model.DailyTaskGrant
		require.NoError(t, model.DB.Where("user_id = ? AND task_id = ?", userId, taskId).Find(&grants).Error)
		if len(grants) > 0 {
			// 等钩子的最后一步（日志）落库，避免测试结束时协程仍在访问已关闭的库
			for time.Now().Before(deadline) {
				var logs int64
				require.NoError(t, model.LOG_DB.Model(&model.Log{}).
					Where("user_id = ? AND type = ?", userId, model.LogTypeSystem).Count(&logs).Error)
				if logs > 0 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			return grants
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("daily task %s was not granted for user %d", taskId, userId)
	return nil
}

// TestDailyTaskProfileRewardAfterEmailBinding 锁定 T12「完善账号资料」的达成路径。
//
// 现状：写入 users.email 的用户侧路径只有邮箱绑定一条
// （model/email_binding.go:141）。绑定成功后 T12 必须发放 8,000 Token。
func TestDailyTaskProfileRewardAfterEmailBinding(t *testing.T) {
	user, identity := setupDailyTaskControllerTest(t)

	// 昵称齐备（注册时昵称取用户名，这里显式补一个）
	require.NoError(t, model.DB.Model(user).Update("display_name", "T12 Tester").Error)

	mailbox := newSecurityMailbox(t)
	flow := startSecurityEmailBinding(t, identity, "t12@example.com", service.VerificationMethodPassword)
	request, err := common.Marshal(map[string]string{
		"flow_token": flow.FlowToken,
		"new_code":   mailbox.code(t, flow.Email),
	})
	require.NoError(t, err)
	response := securityEnrollmentRequest("POST", "/api/oauth/email/bind", string(request), "", identity, EmailBind)
	require.Contains(t, response.Body.String(), `"success":true`)

	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	require.Equal(t, "t12@example.com", stored.Email)

	grants := waitDailyTaskGrant(t, user.Id, model.DailyTaskIdProfile)
	require.Len(t, grants, 1)
	assert.Equal(t, 8000, grants[0].Amount)

	var updated model.User
	require.NoError(t, model.DB.First(&updated, user.Id).Error)
	assert.EqualValues(t, 8000, updated.Quota)
}

// TestDailyTaskProfileRewardSkippedWithoutEmail 锁定"缺邮箱不发放"：
// 管理员改资料与用户自助改昵称都不会写 users.email，T12 必须保持未达成。
func TestDailyTaskProfileRewardSkippedWithoutEmail(t *testing.T) {
	user, _ := setupDailyTaskControllerTest(t)
	require.NoError(t, model.DB.Model(user).Update("display_name", "T12 Tester").Error)

	// 未绑定邮箱：资料齐备条件不成立
	_, err := model.GrantDailyTasksForProfile(user.Id)
	require.NoError(t, err)

	var grants []model.DailyTaskGrant
	require.NoError(t, model.DB.Where("user_id = ? AND task_id = ?", user.Id, model.DailyTaskIdProfile).Find(&grants).Error)
	assert.Empty(t, grants)

	var updated model.User
	require.NoError(t, model.DB.First(&updated, user.Id).Error)
	assert.EqualValues(t, 0, updated.Quota)
}
