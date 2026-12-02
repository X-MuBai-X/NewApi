package controller

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// ============================================================================
// 日常任务赠送 Token —— 后台管理接口
//
// 提供任务目录与档位的可视化编辑、发放流水与对账查询、预算线占用监控、
// 邀请奖励追回与历史数据清理。
// 所有写操作都会经过 model 层的"奖励 ≤ 边际消耗"校验，防止门槛被调低造成印钞。
// ============================================================================

// DailyTaskTierInput 后台提交的单个档位
type DailyTaskTierInput struct {
	Metric        string `json:"metric"`
	Threshold     int    `json:"threshold"`
	Threshold2    int    `json:"threshold2"`
	Amount        int    `json:"amount"`
	AmountCycle   []int  `json:"amount_cycle"`
	UseMultiplier bool   `json:"use_multiplier"`
}

// DailyTaskUpdateRequest 后台提交的任务定义与档位
type DailyTaskUpdateRequest struct {
	Name          string               `json:"name"`
	Description   string               `json:"description"`
	CycleType     string               `json:"cycle_type"`
	MaxCount      int                  `json:"max_count"`
	IncludeInFull bool                 `json:"include_in_full"`
	Enabled       bool                 `json:"enabled"`
	Sort          int                  `json:"sort"`
	Tiers         []DailyTaskTierInput `json:"tiers"`
}

// AdminListDailyTaskCatalog 获取完整任务目录（含停用任务），供后台编辑
func AdminListDailyTaskCatalog(c *gin.Context) {
	catalog, err := model.GetDailyTaskCatalog(true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(catalog))
	for _, item := range catalog {
		tiers := make([]gin.H, 0, len(item.Tiers))
		for _, tier := range item.Tiers {
			cycle := []int{}
			if tier.AmountCycle != "" {
				_ = json.Unmarshal([]byte(tier.AmountCycle), &cycle)
			}
			tiers = append(tiers, gin.H{
				"tier_index":     tier.TierIndex,
				"metric":         tier.Metric,
				"threshold":      tier.Threshold,
				"threshold2":     tier.Threshold2,
				"amount":         tier.Amount,
				"amount_cycle":   cycle,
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
			"enabled":         item.Definition.Enabled,
			"sort":            item.Definition.Sort,
			"version":         item.Definition.Version,
			"tiers":           tiers,
		})
	}
	common.ApiSuccess(c, gin.H{"tasks": items})
}

// AdminUpdateDailyTask 更新任务定义与档位。
//
// 保存前会执行"奖励 ≤ 该行为的边际消耗"校验；不通过时返回 400 与具体原因。
func AdminUpdateDailyTask(c *gin.Context) {
	taskId := c.Param("task_id")
	if taskId == "" {
		common.ApiErrorT(c, "task_id is required")
		return
	}
	var req DailyTaskUpdateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	def, err := model.GetDailyTaskDefinition(taskId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	def.Name = strings.TrimSpace(req.Name)
	if def.Name == "" {
		def.Name = strings.TrimSpace(req.Name)
		if def.Name == "" {
			common.ApiErrorT(c, "Task name is required")
			return
		}
	}
	def.Description = req.Description
	if req.CycleType != "" {
		def.CycleType = req.CycleType
	}
	if req.MaxCount > 0 {
		def.MaxCount = req.MaxCount
	}
	def.IncludeInFull = req.IncludeInFull
	def.Enabled = req.Enabled
	def.Sort = req.Sort

	tiers := make([]*model.DailyTaskTier, 0, len(req.Tiers))
	for i, t := range req.Tiers {
		if t.Amount < 0 || t.Threshold < 0 || t.Threshold2 < 0 {
			common.ApiErrorT(c, "Negative values are not allowed")
			return
		}
		amountCycle := ""
		if len(t.AmountCycle) > 0 {
			raw, err := json.Marshal(t.AmountCycle)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			amountCycle = string(raw)
		}
		tiers = append(tiers, &model.DailyTaskTier{
			TaskId:        taskId,
			TierIndex:     i,
			Metric:        t.Metric,
			Threshold:     t.Threshold,
			Threshold2:    t.Threshold2,
			Amount:        t.Amount,
			AmountCycle:   amountCycle,
			UseMultiplier: t.UseMultiplier,
		})
	}

	if err := model.UpdateDailyTaskDefinition(def, tiers); err != nil {
		if validationErr, ok := err.(*model.DailyTaskTiersValidationError); ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"message": "Tier validation failed: " + validationErr.Error(),
				"data": gin.H{
					"tier_index": validationErr.TierIndex,
					"reason":     validationErr.Reason,
				},
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, gin.H{"task_id": taskId})
}

// AdminListDailyTaskGrants 查询发放流水
func AdminListDailyTaskGrants(c *gin.Context) {
	filter := model.DailyTaskGrantFilter{
		TaskId:       c.Query("task_id"),
		BusinessDate: c.Query("business_date"),
		StartDate:    c.Query("start_date"),
		EndDate:      c.Query("end_date"),
		Page:         common.String2Int(c.Query("page")),
		PageSize:     common.String2Int(c.Query("page_size")),
	}
	if uid := common.String2Int(c.Query("user_id")); uid > 0 {
		filter.UserId = uid
	}
	if revoked := c.Query("revoked"); revoked != "" {
		v := revoked == "true" || revoked == "1"
		filter.Revoked = &v
	}

	grants, total, err := model.GetDailyTaskGrantsForAdmin(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items": grants,
		"total": total,
		"page":  filter.Page,
	})
}

// AdminGetDailyTaskOverview 成本与预算总览
func AdminGetDailyTaskOverview(c *gin.Context) {
	setting := operation_setting.GetDailyTaskSetting()
	totals, err := model.GetDailyTaskGrantTotals()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	budgets, err := model.GetDailyTaskBudgetStatus()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	achievement, err := model.GetDailyTaskAchievementStats(totals.BusinessDate)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"totals":      totals,
		"budgets":     budgets,
		"achievement": achievement,
		"settings": gin.H{
			"enabled":                        setting.Enabled,
			"gray_enabled":                   setting.GrayEnabled,
			"gray_percent":                   setting.GrayPercent,
			"member_coefficient":             setting.MemberCoefficient,
			"new_user_coefficient":           setting.NewUserCoefficient,
			"new_user_window_hours":          setting.NewUserWindowHours,
			"daily_user_limit":               setting.DailyUserLimit,
			"monthly_user_limit_free":        setting.MonthlyUserLimitFree,
			"monthly_user_limit_member":      setting.MonthlyUserLimitMember,
			"global_daily_limit":             setting.GlobalDailyLimit,
			"global_monthly_limit":           setting.GlobalMonthlyLimit,
			"t13_monthly_count":              setting.T13MonthlyCount,
			"t13_monthly_budget":             setting.T13MonthlyBudget,
			"t13_daily_count":                setting.T13DailyCount,
			"t13_invited_user_window_days":   setting.T13InvitedUserWindowDays,
			"warn_ratio":                     setting.WarnRatio,
			"high_ratio":                     setting.HighRatio,
			"reference_call_cost":            setting.ReferenceCallCost,
			"reference_prompt_token_cost":    setting.ReferencePromptTokenCost,
			"reference_completion_tokens":    setting.ReferenceCompletionTokens,
			"reference_completion_token_cost": setting.ReferenceCompletionTokenCost,
		},
	})
}

// AdminListDailyTaskBudgets 列出预算计数器明细
func AdminListDailyTaskBudgets(c *gin.Context) {
	scopes := []string{}
	if raw := c.Query("scopes"); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				scopes = append(scopes, s)
			}
		}
	}
	limit := common.String2Int(c.Query("limit"))
	rows, err := model.ListDailyTaskBudgets(scopes, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows})
}

// AdminRevokeDailyTaskInvite 追回邀请奖励（退款场景）。
//
// 按被邀请人精确定位到具体那一笔：扣减余额、允许余额为负记负债、不删除流水。
func AdminRevokeDailyTaskInvite(c *gin.Context) {
	var req struct {
		InviterId     int `json:"inviter_id"`
		InvitedUserId int `json:"invited_user_id"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.InviterId <= 0 || req.InvitedUserId <= 0 {
		common.ApiErrorT(c, "inviter_id and invited_user_id are required")
		return
	}
	if err := model.RevokeDailyTaskInviteReward(req.InviterId, req.InvitedUserId); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"inviter_id":     req.InviterId,
		"invited_user_id": req.InvitedUserId,
	})
}

// AdminCleanupDailyTaskHistory 清理过期的日常任务中间数据
func AdminCleanupDailyTaskHistory(c *gin.Context) {
	days := common.String2Int(c.Query("retention_days"))
	result, err := model.CleanupDailyTaskHistory(days)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": result})
}

// AdminPreviewDailyTaskCost 预览某组档位配置的成本影响（不写库）。
//
// 用于后台调参时直接看到"满额发放"与"最坏系数"下的成本量级。
func AdminPreviewDailyTaskCost(c *gin.Context) {
	var req struct {
		Tiers []DailyTaskTierInput `json:"tiers"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	setting := operation_setting.GetDailyTaskSetting()
	maxMultiplier := setting.MemberCoefficient * setting.NewUserCoefficient

	base := 0
	worst := 0
	for _, t := range req.Tiers {
		// 七日循环面额按一轮的日均计入每日成本
		amount := t.Amount
		if len(t.AmountCycle) > 0 {
			sum := 0
			for _, v := range t.AmountCycle {
				sum += v
			}
			amount = sum / len(t.AmountCycle)
		}
		base += amount
		worstAmount := amount
		if t.UseMultiplier {
			worstAmount = int(float64(amount) * maxMultiplier)
		}
		worst += worstAmount
	}
	common.ApiSuccess(c, gin.H{
		"base_amount":      base,
		"worst_amount":     worst,
		"max_multiplier":   maxMultiplier,
		"per_user_day_usd": float64(worst) / float64(common.QuotaPerUnit),
	})
}

// AdminDailyTaskSettings 直接读取当前生效的任务配置（供前端表单初始化）
func AdminDailyTaskSettings(c *gin.Context) {
	setting := operation_setting.GetDailyTaskSetting()
	common.ApiSuccess(c, gin.H{
		"enabled":                        setting.Enabled,
		"gray_enabled":                   setting.GrayEnabled,
		"gray_percent":                   setting.GrayPercent,
		"whitelist_users":                setting.WhitelistUsers,
		"member_coefficient":             setting.MemberCoefficient,
		"new_user_coefficient":           setting.NewUserCoefficient,
		"new_user_window_hours":          setting.NewUserWindowHours,
		"daily_user_limit":               setting.DailyUserLimit,
		"monthly_user_limit_free":        setting.MonthlyUserLimitFree,
		"monthly_user_limit_member":      setting.MonthlyUserLimitMember,
		"global_daily_limit":             setting.GlobalDailyLimit,
		"global_monthly_limit":           setting.GlobalMonthlyLimit,
		"t13_monthly_count":              setting.T13MonthlyCount,
		"t13_monthly_budget":             setting.T13MonthlyBudget,
		"t13_daily_count":                setting.T13DailyCount,
		"t13_invited_user_window_days":   setting.T13InvitedUserWindowDays,
		"warn_ratio":                     setting.WarnRatio,
		"high_ratio":                     setting.HighRatio,
	})
}

// AdminResetDailyTaskCatalog 将任务目录恢复为系统内置默认值。
// 仅补齐缺失的任务与档位，不覆盖后台已编辑过的内容。
func AdminResetDailyTaskCatalog(c *gin.Context) {
	if err := model.InitDailyTaskDefinitions(); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"message": "catalog synced"})
}
