package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

// ============================================================================
// 日常任务赠送 Token —— 评估与编排层
//
// 评估流程：
//   1. 灰度判定（白名单优先，其次按用户 ID 稳定哈希百分比）
//   2. 读取任务目录（DB 配置）与用户当日用量快照
//   3. 第一轮：判定不依赖其它任务的任务档位
//   4. 第二轮：判定「当日全勤」——要求所有计入全勤的任务达���各自最高档
//   5. 对新达成的档位逐档发放（幂等 + 上限原子校验）
// ============================================================================

// IsDailyTaskUserParticipating 判断用户是否参与本次灰度
//
// 语义（与后台灰度开关一一对应）：
//   - 总开关关闭                → 无人参与
//   - 白名单                    → 始终参与（优先级最高）
//   - 百分比灰度关闭            → 全量参与
//   - 百分比灰度开启、百分比为 0 → 仅白名单参与（内测阶段）
//   - 百分比灰度开启            → 白名单 + 按稳定哈希命中的百分比
//
// 注意：总开关打开而百分比灰度关闭时是"全量开放"，
// 否则运营打开总开关后会发现没有任何人拿到奖励。
func IsDailyTaskUserParticipating(userId int) bool {
	setting := operation_setting.GetDailyTaskSetting()
	if !setting.Enabled {
		return false
	}
	if operation_setting.IsUserInWhitelist(userId) {
		return true
	}
	if !setting.GrayEnabled {
		// 未开启百分比灰度 = 全量开放
		return true
	}
	if setting.GrayPercent <= 0 {
		// 开启了灰度但比例为 0：只有白名单参与
		return false
	}
	if setting.GrayPercent >= 100 {
		return true
	}
	return dailyTaskGrayBucket(userId) < setting.GrayPercent
}

// dailyTaskGrayBucket 稳定哈希分组，保证同一用户始终落在同一分组
func dailyTaskGrayBucket(userId int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strconv.Itoa(userId)))
	return int(h.Sum32() % 100)
}

// HasCheckedInBusinessDate 检查用户在指定业务日期是否已签到
func HasCheckedInBusinessDate(userId int, businessDate string) (bool, error) {
	var count int64
	err := DB.Model(&Checkin{}).
		Where("user_id = ? AND checkin_date = ?", userId, businessDate).
		Count(&count).Error
	return count > 0, err
}

// IsDailyTaskProfileComplete 判断账号资料是否已完善（邮箱 + 昵称 + 密码）
func IsDailyTaskProfileComplete(userId int) (bool, error) {
	var user User
	err := DB.Select("id", "email", "display_name", "password").
		Where("id = ?", userId).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return user.Email != "" && user.DisplayName != "" && user.Password != "", nil
}

// GetUserCheckinStreakIndex 返回用户签到连续天数在七日面额循环中的下标。
//
// 连续天数从业务日期向前回溯（今天已签到则含今天，否则从昨天起算）。
// 断签后重新回到第 1 天，因此下标始终在 [0, 周期长度) 内。
//
// 下标语义与签到落库顺序对齐：签到面额在写入签到记录之前计算，
// 此时"今天"尚未计入连续天数，因此下标 = 连续天数(截至昨天) % 周期长度。
// 今天已签到后再算，(streak-1) 与之一致，两者不会错位。
func GetUserCheckinStreakIndex(userId int, businessDate string, cycleLen int) int {
	if cycleLen <= 0 {
		return 0
	}
	streak, checkedInToday := GetUserCheckinStreakDetails(userId, businessDate)
	index := streak % cycleLen
	if checkedInToday {
		index = (streak - 1) % cycleLen
	}
	if index < 0 {
		index = 0
	}
	return index
}

// dailyTaskTierBaseAmount 返回档位的实际基础面额。
// 若配置了七日循环面额，则按连续天数下标取值。
func dailyTaskTierBaseAmount(tier *DailyTaskTier, streakIndex int) int {
	if tier.AmountCycle == "" {
		return tier.Amount
	}
	cycle, err := dailyTaskParseAmountCycle(tier.AmountCycle)
	if err != nil || len(cycle) == 0 {
		return tier.Amount
	}
	return cycle[streakIndex%len(cycle)]
}

// dailyTaskSnapshot 一次评估所需的全部数据。
//
// 评估、发放、状态构建共用同一份快照：同一次请求里不再重复读库。
// 任务中心状态接口原本要读三遍（评估 + 状态 + 规则），这里合并为一遍。
type dailyTaskSnapshot struct {
	businessDate string
	businessMonth string
	catalog      []*DailyTaskCatalogItem
	stats        *DailyTaskStats
	checkedIn    bool
	profileReady bool
	progress     map[string]*DailyTaskProgress
	granted      map[string]int
	coefficients *DailyTaskCoefficients
}

// loadDailyTaskSnapshot 读取评估所需数据。
//
// withProfile 决定是否读取账号资料（T12 只需要）；coefficients 延迟到真的要发放时才读，
// 因为绝大多数调用没有新达成的档位。
func loadDailyTaskSnapshot(userId int, withProfile bool) (*dailyTaskSnapshot, error) {
	now := time.Now()
	snapshot := &dailyTaskSnapshot{
		businessDate:  common.GetBusinessDate(now),
		businessMonth: common.GetBusinessMonth(now),
	}
	catalog, err := GetDailyTaskCatalogCached(false)
	if err != nil {
		return nil, err
	}
	if len(catalog) == 0 {
		return snapshot, nil
	}
	snapshot.catalog = catalog

	stats, err := GetDailyTaskStats(userId, snapshot.businessDate)
	if err != nil {
		return nil, err
	}
	snapshot.stats = stats

	checkedIn, err := HasCheckedInBusinessDate(userId, snapshot.businessDate)
	if err != nil {
		return nil, err
	}
	snapshot.checkedIn = checkedIn

	if withProfile {
		profileReady, err := IsDailyTaskProfileComplete(userId)
		if err != nil {
			return nil, err
		}
		snapshot.profileReady = profileReady
	}

	periods := dailyTaskPeriodsFor(catalog, snapshot.businessDate, snapshot.businessMonth)
	progress, err := GetDailyTaskProgressMap(userId, periods)
	if err != nil {
		return nil, err
	}
	snapshot.progress = progress

	granted, err := GetDailyTaskGrantedAmounts(userId, periods)
	if err != nil {
		return nil, err
	}
	snapshot.granted = granted
	return snapshot, nil
}

// ensureCoefficients 按需读取资格系数（只有真的要发放时才需要）。
func (snapshot *dailyTaskSnapshot) ensureCoefficients(userId int) error {
	if snapshot.coefficients != nil {
		return nil
	}
	coefficients, err := GetDailyTaskCoefficients(userId)
	if err != nil {
		return err
	}
	snapshot.coefficients = coefficients
	return nil
}

// GrantDailyTasksForUsage 在用户产生一次成功调用后评估并发放当日任务奖励。
//
// 该函数会写库，调用方应放在异步任务里，不要阻塞模型响应链路。
func GrantDailyTasksForUsage(userId int) ([]*DailyTaskGrantResult, error) {
	if !IsDailyTaskUserParticipating(userId) {
		return nil, nil
	}
	snapshot, err := loadDailyTaskSnapshot(userId, false)
	if err != nil {
		return nil, err
	}
	return evaluateAndGrantDailyTasks(userId, snapshot, DailyTaskCycleDaily)
}

// GrantDailyTasksForProfile 用户资料变更后评估一次性任务
func GrantDailyTasksForProfile(userId int) ([]*DailyTaskGrantResult, error) {
	if !IsDailyTaskUserParticipating(userId) {
		return nil, nil
	}
	snapshot, err := loadDailyTaskSnapshot(userId, true)
	if err != nil {
		return nil, err
	}
	return evaluateAndGrantDailyTasks(userId, snapshot, DailyTaskCycleOnce)
}

// SyncDailyTaskStatus 同步评估并返回任务状态。
//
// 任务中心用这一个入口：评估（每日 + 一次性）与状态构建共用同一份快照，
// 把状态接口的数据库往返降下来（MySQL general_log 实测：请求 SQL 由 29 条降到 11 条）。
func SyncDailyTaskStatus(userId int) (*DailyTaskUserStatus, []*DailyTaskGrantResult, error) {
	snapshot, err := loadDailyTaskSnapshot(userId, true)
	if err != nil {
		return nil, nil, err
	}
	results, err := evaluateAndGrantDailyTasks(userId, snapshot, DailyTaskCycleDaily)
	if err != nil {
		return nil, results, err
	}
	onceResults, err := evaluateAndGrantDailyTasks(userId, snapshot, DailyTaskCycleOnce)
	if err != nil {
		return nil, results, err
	}
	results = append(results, onceResults...)
	status, err := buildUserDailyTaskStatus(userId, snapshot)
	if err != nil {
		return nil, results, err
	}
	return status, results, nil
}

// evaluateAndGrantDailyTasks 评估指定周期类型的任务并发放新达成的档位
func evaluateAndGrantDailyTasks(userId int, snapshot *dailyTaskSnapshot, cycleType string) ([]*DailyTaskGrantResult, error) {
	catalog := snapshot.catalog
	businessDate := snapshot.businessDate
	stats := snapshot.stats
	if len(catalog) == 0 || stats == nil {
		return nil, nil
	}
	ev := &metricEvaluator{
		stats:        stats,
		checkedIn:    snapshot.checkedIn,
		profileReady: snapshot.profileReady,
	}

	// 第一轮：先算出不依赖其它任务的任务档位
	achievedTiers := make(map[string]int, len(catalog))
	highestTiers := make(map[string]int, len(catalog))
	for _, item := range catalog {
		def := item.Definition
		if def.CycleType != cycleType {
			continue
		}
		achieved := evaluateTask(def, item.Tiers, ev)
		achievedTiers[def.TaskId] = achieved
		if len(item.Tiers) > 0 {
			highestTiers[def.TaskId] = len(item.Tiers) - 1
		} else {
			highestTiers[def.TaskId] = -1
		}
	}

	// 第二轮：全勤任务要求所有计入全勤的任务达成各自最高档。
	// 只统计与当前周期同类型的任务：一次性 / 按月任务（如 T12、T13）
	// 不属于"当日全勤"，但它们的档位数可能大于 1，混进来会误判全勤不达成。
	fullAttendanceMet := true
	for _, item := range catalog {
		def := item.Definition
		if !def.IncludeInFull {
			continue
		}
		if def.CycleType != cycleType {
			continue
		}
		if achievedTiers[def.TaskId] < highestTiers[def.TaskId] {
			fullAttendanceMet = false
			break
		}
	}
	ev.fullAttendance = fullAttendanceMet

	// 第三轮：全勤任务自身的档位
	for _, item := range catalog {
		def := item.Definition
		if def.CycleType != cycleType {
			continue
		}
		if def.TaskId == DailyTaskIdFullAttendance {
			achievedTiers[def.TaskId] = evaluateTask(def, item.Tiers, ev)
		}
	}

	// 第四轮：发放
	businessMonth := snapshot.businessMonth
	period := businessDate
	if cycleType == DailyTaskCycleOnce {
		period = dailyTaskOncePeriod
	} else if cycleType == DailyTaskCycleMonthly {
		period = businessMonth
	}

	var results []*DailyTaskGrantResult
	for _, item := range catalog {
		def := item.Definition
		if def.CycleType != cycleType {
			continue
		}
		achieved := achievedTiers[def.TaskId]
		if achieved < 0 {
			continue
		}
		progress := snapshot.progress[dailyTaskProgressKey(def.TaskId, period)]
		grantedTier := -1
		prevAchieved := -1
		prevGranted := -1
		if progress != nil {
			grantedTier = progress.GrantedTier
			prevAchieved = progress.AchievedTier
			prevGranted = progress.GrantedTier
		}
		if achieved <= grantedTier {
			// 已发放到当前档位：只在达成档位本身发生变化时补写进度
			if achieved != prevAchieved {
				if err := saveDailyTaskProgressIfChanged(userId, def.TaskId, period, achieved, grantedTier,
					dailyTaskProgressValue(stats, ev, item.Tiers, achieved), prevAchieved, prevGranted); err != nil {
					return results, err
				}
			}
			continue
		}
		// 真的要发放了才去读资格系数
		if err := snapshot.ensureCoefficients(userId); err != nil {
			return results, err
		}
		for i := grantedTier + 1; i <= achieved; i++ {
			tier := item.Tiers[i]
			baseAmount := dailyTaskTierBaseAmount(tier, dailyTaskStreakIndexForTask(userId, def, businessDate, tier))
			res, err := GrantDailyTaskTier(userId, def.TaskId, period, tier, baseAmount, snapshot.coefficients, 0)
			if err != nil {
				if errors.Is(err, ErrDailyTaskLimitReached) {
					// 触顶：当次不发放、不扣分、不截断，保留进度
					break
				}
				return results, err
			}
			if res != nil && !res.Skipped {
				results = append(results, res)
				// 发放成功后更新快照里的已发放额度，状态构建无需再查
				snapshot.granted[dailyTaskProgressKey(def.TaskId, period)] += res.Amount
			}
			grantedTier = i
		}
		// 更新进度：已达档位与已发档位（仅在变化时写库）
		progressValue := dailyTaskProgressValue(stats, ev, item.Tiers, achieved)
		if err := saveDailyTaskProgressIfChanged(userId, def.TaskId, period, achieved, grantedTier, progressValue, prevAchieved, prevGranted); err != nil {
			return results, err
		}
	}
	return results, nil
}

// dailyTaskStreakIndexForTask 只有签到任务需要七日循环面额
func dailyTaskStreakIndexForTask(userId int, def *DailyTaskDefinition, businessDate string, tier *DailyTaskTier) int {
	if tier.AmountCycle == "" {
		return 0
	}
	cycle, err := dailyTaskParseAmountCycle(tier.AmountCycle)
	if err != nil || len(cycle) == 0 {
		return 0
	}
	return GetUserCheckinStreakIndex(userId, businessDate, len(cycle))
}

// dailyTaskProgressValue 计算进度展示值（当前档位的下一个门槛）
func dailyTaskProgressValue(stats *DailyTaskStats, ev *metricEvaluator, tiers []*DailyTaskTier, achieved int) int {
	if achieved+1 >= len(tiers) {
		return stats.CallCount
	}
	next := tiers[achieved+1]
	switch next.Metric {
	case DailyTaskMetricCallCount:
		return stats.CallCount
	case DailyTaskMetricStreamCount:
		return stats.StreamCount
	case DailyTaskMetricHourBucket:
		return stats.HourBuckets
	case DailyTaskMetricPromptTokens:
		return stats.MaxPromptTokens
	case DailyTaskMetricModelDiversity:
		qualified := 0
		for _, c := range stats.ModelCounts {
			if c >= next.Threshold2 {
				qualified++
			}
		}
		return qualified
	default:
		return 0
	}
}

// dailyTaskParseAmountCycle 解析七日面额循环
func dailyTaskParseAmountCycle(raw string) ([]int, error) {
	if raw == "" {
		return nil, nil
	}
	var cycle []int
	if err := json.Unmarshal([]byte(raw), &cycle); err != nil {
		return nil, err
	}
	return cycle, nil
}

// ---------------------------------------------------------------------------
// 面向前端的用户视图
// ---------------------------------------------------------------------------

// GetUserDailyTaskStatus 读取用户当日的任务状态
func GetUserDailyTaskStatus(userId int) (*DailyTaskUserStatus, error) {
	snapshot, err := loadDailyTaskSnapshot(userId, true)
	if err != nil {
		return nil, err
	}
	return buildUserDailyTaskStatus(userId, snapshot)
}

// buildUserDailyTaskStatus 用快照构建任务中心视图。
//
// 进度与已发放额度都来自批量查询，不再逐个任务回查数据库。
func buildUserDailyTaskStatus(userId int, snapshot *dailyTaskSnapshot) (*DailyTaskUserStatus, error) {
	businessDate := snapshot.businessDate
	businessMonth := snapshot.businessMonth
	setting := operation_setting.GetDailyTaskSetting()
	catalog := snapshot.catalog
	stats := snapshot.stats
	if stats == nil {
		stats = &DailyTaskStats{BusinessDate: businessDate, ModelCounts: map[string]int{}}
	}
	// 上限分档要看会员资格，状态视图必然要用到资格系数
	if err := snapshot.ensureCoefficients(userId); err != nil {
		return nil, err
	}
	coefficients := snapshot.coefficients
	ev := &metricEvaluator{stats: stats, checkedIn: snapshot.checkedIn, profileReady: snapshot.profileReady}

	achievedTiers := map[string]int{}
	highestTiers := map[string]int{}
	for _, item := range catalog {
		def := item.Definition
		if def.TaskId == DailyTaskIdFullAttendance {
			continue
		}
		achievedTiers[def.TaskId] = evaluateTask(def, item.Tiers, ev)
		if len(item.Tiers) > 0 {
			highestTiers[def.TaskId] = len(item.Tiers) - 1
		}
	}
	fullMet := true
	for _, item := range catalog {
		def := item.Definition
		if !def.IncludeInFull {
			continue
		}
		if def.CycleType != DailyTaskCycleDaily {
			// 只统计每日任务：一次性 / 按月任务不属于"当日全勤"
			continue
		}
		if achievedTiers[def.TaskId] < highestTiers[def.TaskId] {
			fullMet = false
			break
		}
	}
	ev.fullAttendance = fullMet

	status := &DailyTaskUserStatus{
		BusinessDate: businessDate,
		Tasks:        make([]*DailyTaskStatus, 0, len(catalog)),
	}
	for _, item := range catalog {
		def := item.Definition
		achieved := achievedTiers[def.TaskId]
		if def.TaskId == DailyTaskIdFullAttendance {
			achieved = evaluateTask(def, item.Tiers, ev)
		}
		period := businessDate
		switch def.CycleType {
		case DailyTaskCycleOnce:
			period = dailyTaskOncePeriod
		case DailyTaskCycleMonthly:
			period = businessMonth
		}
		progress := snapshot.progress[dailyTaskProgressKey(def.TaskId, period)]
		grantedTier := -1
		if progress != nil {
			grantedTier = progress.GrantedTier
		}
		taskStatus := &DailyTaskStatus{
			TaskId:        def.TaskId,
			Name:          def.Name,
			Description:   def.Description,
			CycleType:     def.CycleType,
			AchievedTier:  achieved,
			GrantedTier:   grantedTier,
			ProgressValue: dailyTaskProgressValue(stats, ev, item.Tiers, achieved),
			Tiers:         make([]*DailyTaskTierStatus, 0, len(item.Tiers)),
		}
		for i, tier := range item.Tiers {
			ts := &DailyTaskTierStatus{
				TierIndex:     tier.TierIndex,
				Metric:        tier.Metric,
				Threshold:     tier.Threshold,
				Threshold2:    tier.Threshold2,
				Amount:        tier.Amount,
				UseMultiplier: tier.UseMultiplier,
				Achieved:      i <= achieved,
				Granted:       i <= grantedTier,
			}
			if i <= grantedTier {
				ts.GrantedAmount = snapshot.granted[dailyTaskGrantAmountKey(def.TaskId, period, i)]
			}
			taskStatus.Tiers = append(taskStatus.Tiers, ts)
		}
		if taskStatus.ProgressTarget == 0 && len(item.Tiers) > 0 {
			next := achieved + 1
			if next < len(item.Tiers) {
				taskStatus.ProgressTarget = item.Tiers[next].Threshold
			} else if len(item.Tiers) > 0 {
				taskStatus.ProgressTarget = item.Tiers[len(item.Tiers)-1].Threshold
			}
		}
		status.Tasks = append(status.Tasks, taskStatus)
	}

	// 今日已得与上限
	dailyUsed := GetDailyTaskBudgetUsed(DailyTaskScopeUserDaily, fmt.Sprintf("%d:%s", userId, businessDate))
	monthlyUsed := GetDailyTaskBudgetUsed(DailyTaskScopeUserMonthly, fmt.Sprintf("%d:%s", userId, businessMonth))
	monthlyLimit := setting.GetMonthlyUserLimit(coefficients.IsMember)
	scope := "free"
	if coefficients.IsMember {
		scope = "member"
	}
	status.TotalEarned = dailyUsed
	status.Limits = &DailyTaskLimitInfo{
		DailyLimit:     setting.DailyUserLimit,
		DailyUsed:      dailyUsed,
		MonthlyLimit:   monthlyLimit,
		MonthlyUsed:    monthlyUsed,
		MonthlyScope:   scope,
		MonthlyReached: monthlyUsed >= monthlyLimit,
		BusinessDate:   businessDate,
		BusinessMonth:  businessMonth,
	}
	return status, nil
}

// GetUserDailyTaskInviteStatus 返回 T13 邀请奖励的当月进度
func GetUserDailyTaskInviteStatus(userId int) (used int, limit int, err error) {
	setting := operation_setting.GetDailyTaskSetting()
	businessMonth := common.GetBusinessMonth(time.Now())
	var count int64
	err = DB.Model(&DailyTaskGrant{}).
		Where("user_id = ? AND task_id = ? AND business_date = ?", userId, DailyTaskIdInvite, businessMonth).
		Count(&count).Error
	if err != nil {
		return 0, 0, err
	}
	return int(count), setting.T13MonthlyCount, nil
}
