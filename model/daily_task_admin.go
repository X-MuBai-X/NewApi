package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

// ============================================================================
// 日常任务赠送 Token —— 后台管理支撑
//
// 后台保存档位时必须执行 §3.3 的"奖励 ≤ 行为消耗"硬约束，
// 否则运营把门槛调低就会制造印钞路径。
// ============================================================================

// DailyTaskTiersValidationError 档位配置未通过防印钞检验
type DailyTaskTiersValidationError struct {
	TierIndex int
	Reason    string
}

func (e *DailyTaskTiersValidationError) Error() string {
	return fmt.Sprintf("tier %d: %s", e.TierIndex, e.Reason)
}

// ValidateDailyTaskTiers 校验档位配置是否满足"奖励 ≤ 该行为的边际消耗"。
//
// 校验使用最坏情况系数（会员 × 新号叠乘）与现实基准消耗：
//   - 调用类档位：边际消耗 = (门槛增量) × 参考单次调用消耗
//   - 跨时段档位：边际消耗 = 门槛 × 参考单次调用消耗
//   - 多模型档位：边际消耗 = 模型数 × 每模型次数 × 参考单次调用消耗
//   - 长输入档位：边际消耗 = (门槛增量) × 参考单 prompt token 消耗 + 参考输出 token 消耗
//   - 签到 / 全勤基础档 / 资料完善 / 邀请首充：保底补贴或一次性奖励，不做消耗校验
func ValidateDailyTaskTiers(tiers []*DailyTaskTier) error {
	setting := operation_setting.GetDailyTaskSetting()
	maxMultiplier := setting.MemberCoefficient * setting.NewUserCoefficient
	callCost := float64(setting.ReferenceCallCost)
	promptCost := setting.ReferencePromptTokenCost
	completionCost := float64(setting.ReferenceCompletionTokens) * setting.ReferenceCompletionTokenCost

	prevThreshold := 0
	for _, tier := range tiers {
		var marginal float64
		switch tier.Metric {
		case DailyTaskMetricCallCount, DailyTaskMetricStreamCount:
			marginal = float64(tier.Threshold-prevThreshold) * callCost
		case DailyTaskMetricHourBucket:
			marginal = float64(tier.Threshold) * callCost
		case DailyTaskMetricModelDiversity:
			marginal = float64(tier.Threshold*tier.Threshold2) * callCost
		case DailyTaskMetricPromptTokens:
			marginal = float64(tier.Threshold-prevThreshold) * promptCost
			if prevThreshold == 0 {
				marginal += completionCost
			}
		default:
			prevThreshold = tier.Threshold
			continue
		}
		amount := float64(tier.Amount)
		if tier.UseMultiplier {
			amount *= maxMultiplier
		}
		if amount > marginal {
			return &DailyTaskTiersValidationError{
				TierIndex: tier.TierIndex,
				Reason: fmt.Sprintf(
					"reward %.0f (worst-case multiplier %.2f) exceeds marginal consumption %.0f",
					amount, maxMultiplier, marginal),
			}
		}
		prevThreshold = tier.Threshold
	}
	return nil
}

// UpdateDailyTaskDefinition 更新任务定义与其档位。
// 通过校验后才会写库；档位替换会使版本号自增，已发放的奖励不追溯。
func UpdateDailyTaskDefinition(def *DailyTaskDefinition, tiers []*DailyTaskTier) error {
	if def == nil || def.TaskId == "" {
		return ErrDailyTaskNotFound
	}
	if err := ValidateDailyTaskTiers(tiers); err != nil {
		return err
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		now := common.GetTimestamp()
		res := tx.Model(&DailyTaskDefinition{}).Where("task_id = ?", def.TaskId).
			Updates(map[string]any{
				"name":            def.Name,
				"description":     def.Description,
				"cycle_type":      def.CycleType,
				"max_count":       def.MaxCount,
				"include_in_full": def.IncludeInFull,
				"enabled":         def.Enabled,
				"sort":            def.Sort,
				"version":         gorm.Expr("version + 1"),
				"updated_at":      now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrDailyTaskNotFound
		}
		if err := tx.Where("task_id = ?", def.TaskId).Delete(&DailyTaskTier{}).Error; err != nil {
			return err
		}
		for i, tier := range tiers {
			tier.Id = 0
			tier.TaskId = def.TaskId
			tier.TierIndex = i
			tier.CreatedAt = now
			tier.UpdatedAt = now
			if err := tx.Create(tier).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 目录已变更：立刻让前台的任务目录缓存失效，
	// 否则后台保存后前台最长 30 秒仍在读旧配置。
	InvalidateDailyTaskCatalog()
	return nil
}

// GetUserDailyTaskGrants 查询某个用户的发放流水（按时间倒序）
func GetUserDailyTaskGrants(userId int, limit int) ([]*DailyTaskGrant, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var total int64
	if err := DB.Model(&DailyTaskGrant{}).Where("user_id = ?", userId).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var grants []*DailyTaskGrant
	if err := DB.Where("user_id = ?", userId).Order("id DESC").Limit(limit).Find(&grants).Error; err != nil {
		return nil, 0, err
	}
	return grants, total, nil
}

// DailyTaskGrantFilter 后台流水查询条件
type DailyTaskGrantFilter struct {
	UserId       int
	TaskId       string
	BusinessDate string
	StartDate    string
	EndDate      string
	Revoked      *bool
	Page         int
	PageSize     int
}

// GetDailyTaskGrantsForAdmin 按条件查询发放流水
func GetDailyTaskGrantsForAdmin(filter DailyTaskGrantFilter) ([]*DailyTaskGrant, int64, error) {
	q := DB.Model(&DailyTaskGrant{})
	if filter.UserId > 0 {
		q = q.Where("user_id = ?", filter.UserId)
	}
	if filter.TaskId != "" {
		q = q.Where("task_id = ?", filter.TaskId)
	}
	if filter.BusinessDate != "" {
		q = q.Where("business_date = ?", filter.BusinessDate)
	}
	if filter.StartDate != "" {
		q = q.Where("business_date >= ?", filter.StartDate)
	}
	if filter.EndDate != "" {
		q = q.Where("business_date <= ?", filter.EndDate)
	}
	if filter.Revoked != nil {
		q = q.Where("revoked = ?", *filter.Revoked)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 || pageSize > 500 {
		pageSize = 50
	}
	var grants []*DailyTaskGrant
	if err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&grants).Error; err != nil {
		return nil, 0, err
	}
	return grants, total, nil
}

// GetDailyTaskBudgetOverview 返回各预算线的占用情况，供后台展示与熔断判断
func GetDailyTaskBudgetOverview() (map[string]int, error) {
	now := common.GetTimestamp()
	nowTime := time.Unix(now, 0)
	businessDate := common.GetBusinessDate(nowTime)
	businessMonth := common.GetBusinessMonth(nowTime)
	out := map[string]int{
		DailyTaskScopeGlobalDaily:   GetDailyTaskBudgetUsed(DailyTaskScopeGlobalDaily, businessDate),
		DailyTaskScopeGlobalMonthly: GetDailyTaskBudgetUsed(DailyTaskScopeGlobalMonthly, businessMonth),
		DailyTaskScopeT13Monthly:    GetDailyTaskBudgetUsed(DailyTaskScopeT13Monthly, businessMonth),
	}
	return out, nil
}
