package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// DailyTaskGrantTotals 发放汇总
type DailyTaskGrantTotals struct {
	BusinessDate   string `json:"business_date"`
	BusinessMonth  string `json:"business_month"`
	DayAmount      int    `json:"day_amount"`
	MonthAmount    int    `json:"month_amount"`
	DayCount       int    `json:"day_count"`
	MonthCount     int    `json:"month_count"`
	RevokedAmount  int    `json:"revoked_amount"`
	RevokedCount   int    `json:"revoked_count"`
}

// GetDailyTaskGrantTotals 汇总当日与当月的发放与追回金额
func GetDailyTaskGrantTotals() (*DailyTaskGrantTotals, error) {
	businessDate := common.GetBusinessDate(time.Now())
	businessMonth := common.GetBusinessMonth(time.Now())
	out := &DailyTaskGrantTotals{
		BusinessDate:  businessDate,
		BusinessMonth: businessMonth,
	}

	var day int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("grant_date = ? AND revoked = ?", businessDate, false).
		Select("COALESCE(SUM(amount), 0)").Scan(&day).Error; err != nil {
		return nil, err
	}
	out.DayAmount = int(day)

	var dayCount int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("grant_date = ? AND revoked = ?", businessDate, false).
		Count(&dayCount).Error; err != nil {
		return nil, err
	}
	out.DayCount = int(dayCount)

	var month int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("grant_date LIKE ? AND revoked = ?", businessMonth+"-%", false).
		Select("COALESCE(SUM(amount), 0)").Scan(&month).Error; err != nil {
		return nil, err
	}
	out.MonthAmount = int(month)

	var monthCount int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("grant_date LIKE ? AND revoked = ?", businessMonth+"-%", false).
		Count(&monthCount).Error; err != nil {
		return nil, err
	}
	out.MonthCount = int(monthCount)

	var revoked int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("revoked = ?", true).
		Select("COALESCE(SUM(amount), 0)").Scan(&revoked).Error; err != nil {
		return nil, err
	}
	out.RevokedAmount = int(revoked)

	var revokedCount int64
	if err := DB.Model(&DailyTaskGrant{}).Where("revoked = ?", true).Count(&revokedCount).Error; err != nil {
		return nil, err
	}
	out.RevokedCount = int(revokedCount)

	return out, nil
}

// DailyTaskTaskAchievement 单个任务在指定日期的达成人数统计
type DailyTaskTaskAchievement struct {
	TaskId        string `json:"task_id"`
	Name          string `json:"name"`
	GrantedUsers  int    `json:"granted_users"`
	GrantedAmount int    `json:"granted_amount"`
}

// GetDailyTaskAchievementStats 统计各任务在指定业务日期的领取人数与金额。
// 领取人数按去重用户数统计，口径与流水表一致。
func GetDailyTaskAchievementStats(businessDate string) ([]*DailyTaskTaskAchievement, error) {
	rows := make([]*DailyTaskTaskAchievement, 0, 12)
	defs, err := GetDailyTaskCatalog(true)
	if err != nil {
		return nil, err
	}
	for _, item := range defs {
		stat := &DailyTaskTaskAchievement{TaskId: item.Definition.TaskId, Name: item.Definition.Name}
		var users int64
		if err := DB.Model(&DailyTaskGrant{}).
			Where("task_id = ? AND grant_date = ? AND revoked = ?", item.Definition.TaskId, businessDate, false).
			Distinct("user_id").Count(&users).Error; err != nil {
			return nil, err
		}
		stat.GrantedUsers = int(users)
		var amount int64
		if err := DB.Model(&DailyTaskGrant{}).
			Where("task_id = ? AND grant_date = ? AND revoked = ?", item.Definition.TaskId, businessDate, false).
			Select("COALESCE(SUM(amount), 0)").Scan(&amount).Error; err != nil {
			return nil, err
		}
		stat.GrantedAmount = int(amount)
		rows = append(rows, stat)
	}
	return rows, nil
}

// DailyTaskBudgetStatus 单条预算线的占用状态
type DailyTaskBudgetStatus struct {
	Scope      string  `json:"scope"`
	Period     string  `json:"period"`
	UsedAmount int     `json:"used_amount"`
	Limit      int     `json:"limit"`
	Ratio      float64 `json:"ratio"`
	Level      string  `json:"level"`
}

// GetDailyTaskBudgetStatus 汇总各预算线的占用与预警级别。
//
// 预警级别：normal / warn(>=70%) / high(>=90%)，达到上限即熔断。
func GetDailyTaskBudgetStatus() ([]*DailyTaskBudgetStatus, error) {
	setting := operation_setting.GetDailyTaskSetting()
	now := time.Now()
	businessDate := common.GetBusinessDate(now)
	businessMonth := common.GetBusinessMonth(now)

	type scopeDef struct {
		scope  string
		period string
		limit  int
	}
	scopes := []scopeDef{
		{DailyTaskScopeGlobalDaily, businessDate, setting.GlobalDailyLimit},
		{DailyTaskScopeGlobalMonthly, businessMonth, setting.GlobalMonthlyLimit},
		{DailyTaskScopeT13Monthly, businessMonth, setting.T13MonthlyBudget},
	}

	out := make([]*DailyTaskBudgetStatus, 0, len(scopes))
	for _, s := range scopes {
		used := GetDailyTaskBudgetUsed(s.scope, s.period)
		status := &DailyTaskBudgetStatus{
			Scope:      s.scope,
			Period:     s.period,
			UsedAmount: used,
			Limit:      s.limit,
		}
		if s.limit > 0 {
			status.Ratio = float64(used) / float64(s.limit)
		}
		switch {
		case s.limit > 0 && used >= s.limit:
			status.Level = "circuit_breaker"
		case status.Ratio >= setting.HighRatio:
			status.Level = "high"
		case status.Ratio >= setting.WarnRatio:
			status.Level = "warn"
		default:
			status.Level = "normal"
		}
		out = append(out, status)
	}
	return out, nil
}
