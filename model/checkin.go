package model

import (
	"math/rand"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Checkin 签到记录
type Checkin struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId       int    `json:"user_id" gorm:"not null;uniqueIndex:idx_user_checkin_date"`
	CheckinDate  string `json:"checkin_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_user_checkin_date"` // 格式: YYYY-MM-DD
	QuotaAwarded int    `json:"quota_awarded" gorm:"not null"`
	CreatedAt    int64  `json:"created_at" gorm:"bigint"`
}

// CheckinRecord 用于API返回的签到记录（不包含敏感字段）
type CheckinRecord struct {
	CheckinDate  string `json:"checkin_date"`
	QuotaAwarded int    `json:"quota_awarded"`
}

func (Checkin) TableName() string {
	return "checkins"
}

// GetUserCheckinRecords 获取用户在指定日期范围内的签到记录
func GetUserCheckinRecords(userId int, startDate, endDate string) ([]Checkin, error) {
	var records []Checkin
	err := DB.Where("user_id = ? AND checkin_date >= ? AND checkin_date <= ?",
		userId, startDate, endDate).
		Order("checkin_date DESC").
		Find(&records).Error
	return records, err
}

// HasCheckedInToday 检查用户今天是否已签到（业务时区）
func HasCheckedInToday(userId int) (bool, error) {
	today := common.GetBusinessDate(time.Now())
	var count int64
	err := DB.Model(&Checkin{}).
		Where("user_id = ? AND checkin_date = ?", userId, today).
		Count(&count).Error
	return count > 0, err
}

// UserCheckin 执行用户签到。
//
// 签到即日常任务 T1：面额由连续签到天数决定（七日循环 1,200–1,800），
// 发放走统一的发放引擎（幂等唯一索引 + 额度上限校验 + 流水），
// 因此签到额度同样受个人日顶 / 月顶与全局熔断线约束。
//
// 未启用任务体系时回落到签到设置里的随机面额，保持既有行为。
func UserCheckin(userId int) (*Checkin, error) {
	setting := operation_setting.GetCheckinSetting()
	if !setting.Enabled {
		return nil, common.NewMessage("Check-in feature is not enabled")
	}

	// 业务时区的"今天"。签到连续天数、上限统计窗口统一按此时区计算。
	businessDate := common.GetBusinessDate(time.Now())

	// 检查今天是否已签到
	hasChecked, err := HasCheckedInBusinessDate(userId, businessDate)
	if err != nil {
		return nil, err
	}
	if hasChecked {
		return nil, common.NewMessage("Already checked in today")
	}

	// 先算面额再落库：连续天数的下标以"截至昨天"的连签为准，
	// 先落库再算会让下标偏移一格。
	quotaAwarded, useTask, err := ResolveDailyTaskCheckinAmount(userId, businessDate)
	if err != nil {
		return nil, err
	}
	if !useTask {
		// 未启用任务体系：沿用签到设置的随机面额
		quotaAwarded = setting.MinQuota
		if setting.MaxQuota > setting.MinQuota {
			quotaAwarded = setting.MinQuota + rand.Intn(setting.MaxQuota-setting.MinQuota+1)
		}
	}

	checkin := &Checkin{
		UserId:       userId,
		CheckinDate:  businessDate,
		QuotaAwarded: 0,
		CreatedAt:    time.Now().Unix(),
	}

	// 先写签到记录：数据库有唯一约束 (user_id, checkin_date)，可防止并发重复签到。
	// 签到记录代表"到场"这一行为，即使触顶也要保留（进度照常累计）。
	if err := DB.Create(checkin).Error; err != nil {
		return nil, common.NewMessage("Check-in failed, please try again later")
	}

	if !useTask {
		// 非任务体系：直接加额度（沿用原有 SQLite 非事务分支）
		if err := IncreaseUserQuota(userId, quotaAwarded, true); err != nil {
			// 如果增加额度失败，需要回滚签到记录
			DB.Delete(checkin)
			return nil, common.NewMessage("Check-in failed: quota update error")
		}
		checkin.QuotaAwarded = quotaAwarded
		DB.Model(&Checkin{}).Where("id = ?", checkin.Id).Update("quota_awarded", quotaAwarded)
		return checkin, nil
	}

	// 任务体系：走发放引擎。触顶时不发放但不报错，签到记录保留。
	granted, err := GrantDailyTaskCheckinReward(userId, businessDate, quotaAwarded)
	if err != nil {
		// 发放异常不应让签到失败：签到行为已记录，奖励可由后续评估补发
		common.SysLog(common.LogText("daily task: failed to grant checkin reward for user %d: %s", userId, err.Error()))
		return checkin, nil
	}
	checkin.QuotaAwarded = granted
	if granted != quotaAwarded {
		DB.Model(&Checkin{}).Where("id = ?", checkin.Id).Update("quota_awarded", granted)
	}
	return checkin, nil
}

// GetUserCheckinStats 获取用户签到统计信息
func GetUserCheckinStats(userId int, month string) (map[string]any, error) {
	// 获取指定月份的所有签到记录
	startDate := month + "-01"
	endDate := month + "-31"

	records, err := GetUserCheckinRecords(userId, startDate, endDate)
	if err != nil {
		return nil, err
	}

	// 转换为不包含敏感字段的记录
	checkinRecords := make([]CheckinRecord, len(records))
	for i, r := range records {
		checkinRecords[i] = CheckinRecord{
			CheckinDate:  r.CheckinDate,
			QuotaAwarded: r.QuotaAwarded,
		}
	}

	// 检查今天是否已签到
	hasCheckedToday, _ := HasCheckedInToday(userId)

	// 获取用户所有时间的签到统计
	var totalCheckins int64
	var totalQuota int64
	DB.Model(&Checkin{}).Where("user_id = ?", userId).Count(&totalCheckins)
	DB.Model(&Checkin{}).Where("user_id = ?", userId).Select("COALESCE(SUM(quota_awarded), 0)").Scan(&totalQuota)

	// 连续签到天数与今日面额（任务体系启用时为七日循环面额）
	businessDate := common.GetBusinessDate(time.Now())
	streak := GetUserCheckinStreak(userId, businessDate)
	todayAmount, useTask, err := ResolveDailyTaskCheckinAmount(userId, businessDate)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"total_quota":      totalQuota,      // 所有时间累计获得的额度
		"total_checkins":   totalCheckins,   // 所有时间累计签到次数
		"checkin_count":    len(records),    // 本月签到次数
		"checked_in_today": hasCheckedToday, // 今天是否已签到
		"records":          checkinRecords,  // 本月签到记录详情（不含id和user_id）
		"streak":           streak,          // 当前连续签到天数
		"today_amount":     todayAmount,     // 今日签到可得额度
		"task_driven":      useTask,         // 是否按日常任务目录发放
	}, nil
}

// GetUserCheckinStreak 返回用户截至指定业务日期的连续签到天数。
// 今天已签到则含今天，否则从昨天起算（断签归零）。
func GetUserCheckinStreak(userId int, businessDate string) int {
	streak, _ := GetUserCheckinStreakDetails(userId, businessDate)
	return streak
}

// GetUserCheckinStreakDetails 返回连续签到天数与"今天是否已签到"。
//
// 连续天数从业务日期向前回溯：今天已签到则含今天，否则从昨天起算。
func GetUserCheckinStreakDetails(userId int, businessDate string) (int, bool) {
	anchor, err := time.ParseInLocation("2006-01-02", businessDate, common.BusinessLocation)
	if err != nil {
		return 0, false
	}
	start := anchor.AddDate(0, 0, -90).Format("2006-01-02")
	records, err := GetUserCheckinRecords(userId, start, businessDate)
	if err != nil {
		return 0, false
	}
	set := make(map[string]struct{}, len(records))
	for _, r := range records {
		set[r.CheckinDate] = struct{}{}
	}
	checkedInToday := false
	if _, ok := set[businessDate]; ok {
		checkedInToday = true
	}
	cursor := anchor
	if !checkedInToday {
		cursor = anchor.AddDate(0, 0, -1)
	}
	streak := 0
	for {
		key := cursor.Format("2006-01-02")
		if _, ok := set[key]; !ok {
			break
		}
		streak++
		cursor = cursor.AddDate(0, 0, -1)
		if streak > 365 {
			break
		}
	}
	return streak, checkedInToday
}
