package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetDailyTaskStatus 获取当前用户的日常任务状态：任务清单、档位进度、今日已得与额度上限。
//
// 该接口会先做一次同步评估，保证返回的进度与最新的服务端事件一致。
func GetDailyTaskStatus(c *gin.Context) {
	userId := c.GetInt("id")
	setting := operation_setting.GetDailyTaskSetting()
	if !setting.Enabled {
		common.ApiSuccessT(c, "Daily task feature is not enabled", gin.H{
			"enabled": false,
			"tasks":   []*model.DailyTaskStatus{},
		})
		return
	}

	// 一次请求内完成「评估 + 状态构建」：
	// 评估（每日 + 一次性）与状态视图共用同一份快照，
	// 避免三遍重复读库（MySQL general_log 实测：请求 SQL 由 29 条降到 11 条）。
	status, _, err := model.SyncDailyTaskStatus(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteUsed, inviteLimit, err := model.GetUserDailyTaskInviteStatus(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	common.ApiSuccessT(c, "Daily task status", gin.H{
		"enabled":       true,
		"business_date": status.BusinessDate,
		"total_earned":  status.TotalEarned,
		"tasks":         status.Tasks,
		"limits":        status.Limits,
		"invite": gin.H{
			"used":  inviteUsed,
			"limit": inviteLimit,
		},
	})
}

// GetDailyTaskHistory 获取当前用户最近的日常任务发放流水
func GetDailyTaskHistory(c *gin.Context) {
	userId := c.GetInt("id")
	limit := common.String2Int(c.DefaultQuery("limit", "50"))

	grants, total, err := model.GetUserDailyTaskGrants(userId, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccessT(c, "Daily task history", gin.H{
		"items": grants,
		"total": total,
	})
}

// GetDailyTaskRules 获取当前用户可见的任务规则说明（面额、门槛、上限），
// 供活动页与任务中心展示，不含任何其他用户的数据。
func GetDailyTaskRules(c *gin.Context) {
	setting := operation_setting.GetDailyTaskSetting()
	catalog, err := model.GetDailyTaskCatalogCached(false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(catalog))
	for _, item := range catalog {
		tiers := make([]gin.H, 0, len(item.Tiers))
		for _, tier := range item.Tiers {
			tiers = append(tiers, gin.H{
				"tier_index":     tier.TierIndex,
				"metric":         tier.Metric,
				"threshold":      tier.Threshold,
				"threshold2":     tier.Threshold2,
				"amount":         tier.Amount,
				"use_multiplier": tier.UseMultiplier,
			})
		}
		items = append(items, gin.H{
			"task_id":         item.Definition.TaskId,
			"name":            item.Definition.Name,
			"description":     item.Definition.Description,
			"cycle_type":      item.Definition.CycleType,
			"max_count":       item.Definition.MaxCount,
			"include_in_full": item.Definition.IncludeInFull,
			"tiers":           tiers,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enabled":              setting.Enabled,
			"member_coefficient":   setting.MemberCoefficient,
			"new_user_coefficient": setting.NewUserCoefficient,
			"new_user_window_hours": setting.NewUserWindowHours,
			"daily_limit":           setting.DailyUserLimit,
			"monthly_limit_free":    setting.MonthlyUserLimitFree,
			"monthly_limit_member":  setting.MonthlyUserLimitMember,
			"tasks":                 items,
		},
	})
}
