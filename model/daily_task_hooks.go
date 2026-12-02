package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

// ============================================================================
// 日常任务赠送 Token —— 事件钩子
//
// 四类触发点（文档 §3.7）：
//   1. relay 成功回调  → 已在 model/log.go 的 RecordConsumeLog 内单点挂钩
//   2. 签到成功        → T1，面额由连续签到天数决定
//   3. 账号资料变更    → T12，终身一次
//   4. 支付成功        → T13，邀请人奖励
//
// 所有钩子都必须满足：幂等（唯一索引）、不阻断主流程（失败只记日志）、
// 不超过额度上限（触顶时不发放、不扣分、不截断）。
// ============================================================================

// ---------------------------------------------------------------------------
// T1 每日签到
// ---------------------------------------------------------------------------

// ResolveDailyTaskCheckinAmount 计算签到任务（T1）当日应发放的面额。
//
// 返回值语义：
//   - useTask=false：任务体系未启用或 T1 已停用，调用方回落到签到设置的随机面额
//   - useTask=true 且 amount>0：按 T1 七日循环面额发放
//   - useTask=true 且 amount=0：任务体系已生效，但该用户不在灰度范围内，本次签到不发放任务奖励
func ResolveDailyTaskCheckinAmount(userId int, businessDate string) (int, bool, error) {
	if !operation_setting.IsDailyTaskEnabled() {
		return 0, false, nil
	}
	def, err := GetDailyTaskDefinition(DailyTaskIdCheckin)
	if err != nil {
		if errors.Is(err, ErrDailyTaskNotFound) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if !def.Enabled {
		return 0, false, nil
	}
	tiers, err := GetDailyTaskTiers(DailyTaskIdCheckin)
	if err != nil {
		return 0, false, err
	}
	if len(tiers) == 0 {
		return 0, false, nil
	}
	if !IsDailyTaskUserParticipating(userId) {
		// 灰度之外的用户：签到记录照常写入，但不发放任务奖励
		return 0, true, nil
	}
	tier := tiers[0]
	cycle, err := dailyTaskParseAmountCycle(tier.AmountCycle)
	if err != nil {
		return 0, false, err
	}
	if len(cycle) == 0 {
		return tier.Amount, true, nil
	}
	index := GetUserCheckinStreakIndex(userId, businessDate, len(cycle))
	return cycle[index%len(cycle)], true, nil
}

// GrantDailyTaskCheckinReward 发放签到任务（T1）当日奖励，返回实际到账额度。
//
// 触顶（个人日顶 / 月顶 / 全局熔断）时返回 0 且不报错：
// 签到记录照常写入，进度照常累计，只是奖励不再发放（文档 §5.4 触顶语义）。
func GrantDailyTaskCheckinReward(userId int, businessDate string, baseAmount int) (int, error) {
	if baseAmount <= 0 {
		return 0, nil
	}
	if !IsDailyTaskUserParticipating(userId) {
		return 0, nil
	}
	tiers, err := GetDailyTaskTiers(DailyTaskIdCheckin)
	if err != nil {
		return 0, err
	}
	if len(tiers) == 0 {
		return 0, nil
	}
	coefficients, err := GetDailyTaskCoefficients(userId)
	if err != nil {
		return 0, err
	}
	tier := tiers[0]
	res, err := GrantDailyTaskTier(userId, DailyTaskIdCheckin, businessDate, tier, baseAmount, coefficients, 0)
	if err != nil {
		if errors.Is(err, ErrDailyTaskLimitReached) {
			// 触顶：不发放、不扣分、不截断
			_ = saveDailyTaskProgressIfChanged(userId, DailyTaskIdCheckin, businessDate, 0, -1, 0, 0, 0)
			return 0, nil
		}
		return 0, err
	}
	granted := 0
	if res != nil && !res.Skipped {
		granted = res.Amount
	}
	grantedTier := -1
	if granted > 0 {
		grantedTier = 0
	}
	_ = saveDailyTaskProgressIfChanged(userId, DailyTaskIdCheckin, businessDate, 0, grantedTier, 0, -1, -1)
	return granted, nil
}

// ---------------------------------------------------------------------------
// T12 完善账号资料
// ---------------------------------------------------------------------------

// TriggerDailyTaskProfileReward 账号资料变更后评估 T12（终身一次）。
//
// 异步执行，不阻塞资料更新的响应。
func TriggerDailyTaskProfileReward(userId int) {
	if userId <= 0 || !operation_setting.IsDailyTaskEnabled() {
		return
	}
	gopool.Go(func() {
		if _, err := GrantDailyTasksForProfile(userId); err != nil {
			common.SysLog(common.LogText("daily task: failed to evaluate profile task for user %d: %s", userId, err.Error()))
		}
	})
}

// ---------------------------------------------------------------------------
// T13 邀请好友完成首充
// ---------------------------------------------------------------------------

// TriggerDailyTaskInviteReward 被邀请人完成一次真实支付后触发 T13。
//
// currentTopUpId 为本次支付对应的充值记录 ID：判定"首笔支付"时需要排除它，
// 否则本次支付自身会被计入历史支付笔数。
// 异步执行，不阻塞支付回调。
func TriggerDailyTaskInviteReward(payingUserId int, currentTopUpId int) {
	if payingUserId <= 0 || !operation_setting.IsDailyTaskEnabled() {
		return
	}
	gopool.Go(func() {
		if err := triggerDailyTaskInviteRewardSync(payingUserId, currentTopUpId); err != nil {
			common.SysLog(common.LogText("daily task: failed to evaluate invite task for user %d: %s", payingUserId, err.Error()))
		}
	})
}

func triggerDailyTaskInviteRewardSync(payingUserId int, currentTopUpId int) error {
	setting := operation_setting.GetDailyTaskSetting()

	var user User
	if err := DB.Select("id", "inviter_id", "created_at").Where("id = ?", payingUserId).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if user.InviterId <= 0 || user.InviterId == payingUserId {
		// 没有邀请人，或自我邀请（文档 §3.6 硬规则）
		return nil
	}

	// 被邀请人必须是"新注册"账号：注册后限定天数内完成首充
	if user.CreatedAt > 0 {
		window := int64(setting.T13InvitedUserWindowDays) * 24 * 3600
		if window > 0 && common.GetTimestamp()-user.CreatedAt > window {
			return nil
		}
	}

	// 必须是首笔支付：统计本次之外的其它成功充值笔数
	var priorTopups int64
	priorQuery := DB.Model(&TopUp{}).
		Where("user_id = ? AND status = ?", payingUserId, common.TopUpStatusSuccess)
	if currentTopUpId > 0 {
		priorQuery = priorQuery.Where("id != ?", currentTopUpId)
	}
	if err := priorQuery.Count(&priorTopups).Error; err != nil {
		return err
	}
	if priorTopups > 0 {
		return nil
	}

	// 邀请人必须参与灰度
	if !IsDailyTaskUserParticipating(user.InviterId) {
		return nil
	}

	res, err := GrantDailyTaskInviteReward(user.InviterId, payingUserId)
	if err != nil {
		return err
	}
	if res != nil && !res.Skipped && res.Amount > 0 {
		RecordLog(user.InviterId, LogTypeSystem, common.NewMessage("Invite reward for friend first recharge, received {{quota}}", map[string]any{
			"quota": res.Amount,
		}))
	}
	return nil
}

// GrantDailyTaskInviteReward 邀请好友完成首充时发放 T13 奖励。
//
// 该奖励走独立预算线，不占用个人日顶 / 月顶与全局日 / 月熔断线（文档 §3.6、§5.4）。
func GrantDailyTaskInviteReward(inviterId int, invitedUserId int) (*DailyTaskGrantResult, error) {
	if !IsDailyTaskUserParticipating(inviterId) {
		return nil, nil
	}
	def, err := GetDailyTaskDefinition(DailyTaskIdInvite)
	if err != nil {
		if errors.Is(err, ErrDailyTaskNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if !def.Enabled {
		return nil, nil
	}
	tiers, err := GetDailyTaskTiers(DailyTaskIdInvite)
	if err != nil {
		return nil, err
	}
	if len(tiers) == 0 {
		return nil, nil
	}
	setting := operation_setting.GetDailyTaskSetting()
	businessMonth := common.GetBusinessMonth(time.Now())
	businessDate := common.GetBusinessDate(time.Now())

	// 同一被邀请人只计一次（跨月永久有效，不随月度重置重新触发）
	var existing int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("user_id = ? AND task_id = ? AND ref_user_id = ?", inviterId, DailyTaskIdInvite, invitedUserId).
		Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return &DailyTaskGrantResult{TaskId: DailyTaskIdInvite, Skipped: true, Reason: "invited user already rewarded"}, nil
	}

	// 邀请人每自然月次数上限
	var used int64
	if err := DB.Model(&DailyTaskGrant{}).
		Where("user_id = ? AND task_id = ? AND business_date = ?", inviterId, DailyTaskIdInvite, businessMonth).
		Count(&used).Error; err != nil {
		return nil, err
	}
	if setting.T13MonthlyCount > 0 && int(used) >= setting.T13MonthlyCount {
		return &DailyTaskGrantResult{TaskId: DailyTaskIdInvite, Skipped: true, Reason: "monthly count limit reached"}, nil
	}
	if def.MaxCount > 0 && int(used) >= def.MaxCount {
		return &DailyTaskGrantResult{TaskId: DailyTaskIdInvite, Skipped: true, Reason: "monthly count limit reached"}, nil
	}

	// 单个邀请人单日次数上限（文档 §3.6 额外保护）
	if setting.T13DailyCount > 0 {
		var dailyUsed int64
		if err := DB.Model(&DailyTaskGrant{}).
			Where("user_id = ? AND task_id = ? AND grant_date = ? AND revoked = ?", inviterId, DailyTaskIdInvite, businessDate, false).
			Count(&dailyUsed).Error; err != nil {
			return nil, err
		}
		if int(dailyUsed) >= setting.T13DailyCount {
			return &DailyTaskGrantResult{TaskId: DailyTaskIdInvite, Skipped: true, Reason: "daily count limit reached"}, nil
		}
	}

	coefficients, err := GetDailyTaskCoefficients(inviterId)
	if err != nil {
		return nil, err
	}
	tier := tiers[0]
	return GrantDailyTaskTier(inviterId, DailyTaskIdInvite, businessMonth, tier, tier.Amount, coefficients, invitedUserId)
}

// RevokeDailyTaskInviteReward 退款后追回邀请奖励：扣减余额、允许为负记负债、不删除流水。
//
// 按被邀请人精确定位到具体那一笔，而不是按当月批量扣减。
// T13 退款后的追回必须生效，不受 24 小时追回窗口限制（文档 §3.7）。
func RevokeDailyTaskInviteReward(inviterId int, invitedUserId int) error {
	var grants []*DailyTaskGrant
	if err := DB.Where("user_id = ? AND task_id = ? AND ref_user_id = ? AND revoked = ?",
		inviterId, DailyTaskIdInvite, invitedUserId, false).
		Order("id ASC").Find(&grants).Error; err != nil {
		return err
	}
	if len(grants) == 0 {
		return nil
	}

	// 按发放月份分组回滚预算占用（T13 的预算周期是自然月）
	releaseByPeriod := map[string]int{}
	total := 0
	for _, g := range grants {
		total += g.Amount
		releaseByPeriod[g.BusinessDate] += g.Amount
	}

	err := DB.Transaction(func(tx *gorm.DB) error {
		// 扣减余额，允许为负（记负债）
		if err := tx.Model(&User{}).
			Where("id = ?", inviterId).
			Update("quota", gorm.Expr("quota - ?", total)).Error; err != nil {
			return err
		}
		// 标记追回，流水只追加不删除
		ids := make([]int, 0, len(grants))
		for _, g := range grants {
			ids = append(ids, g.Id)
		}
		if err := tx.Model(&DailyTaskGrant{}).
			Where("id IN ?", ids).
			Updates(map[string]any{
				"revoked":       true,
				"revoke_reason": "invite refunded",
			}).Error; err != nil {
			return err
		}
		// 回滚预算占用
		for period, amount := range releaseByPeriod {
			releaseDailyTaskBudget(tx, DailyTaskScopeT13Monthly, period, amount)
		}
		return nil
	})
	if err != nil {
		return err
	}

	go func() {
		if err := cacheDecrUserQuota(inviterId, int64(total)); err != nil {
			common.SysLog(common.LogText("daily task: failed to update quota cache: %s", err.Error()))
		}
	}()
	RecordLog(inviterId, LogTypeSystem, common.NewMessage("Invite reward revoked after refund, deducted {{quota}}", map[string]any{
		"quota": total,
	}))
	return nil
}

// ---------------------------------------------------------------------------
// 清理
// ---------------------------------------------------------------------------

// CleanupDailyTaskHistory 清理过期的日常任务中间数据。
//
// 保留策略：
//   - 用量聚合（usages / model_usages）：保留最近 90 天
//   - 进度（progresses）：保留最近 90 天
//   - 预算计数器（budgets）：保留最近 120 天的个人计数器，
//     全局计数器保留最近 400 天（用于月度对账）
// 发放流水不清理，作为对账依据长期保留。
func CleanupDailyTaskHistory(retentionDays int) (map[string]int64, error) {
	if retentionDays <= 0 {
		retentionDays = 90
	}
	budgetRetentionDays := retentionDays + 30
	globalBudgetRetentionDays := budgetRetentionDays + 280
	result := map[string]int64{}

	cutoff := common.GetBusinessDate(time.Now().AddDate(0, 0, -retentionDays))
	globalCutoff := common.GetBusinessDate(time.Now().AddDate(0, 0, -globalBudgetRetentionDays))
	budgetCutoff := common.GetBusinessDate(time.Now().AddDate(0, 0, -budgetRetentionDays))

	res := DB.Where("business_date < ?", cutoff).Delete(&DailyTaskUsage{})
	result["usages"] = res.RowsAffected
	res = DB.Where("business_date < ?", cutoff).Delete(&DailyTaskModelUsage{})
	result["model_usages"] = res.RowsAffected
	res = DB.Where("business_date < ?", cutoff).Delete(&DailyTaskProgress{})
	result["progresses"] = res.RowsAffected
	res = DB.Where("scope IN ? AND period < ?",
		[]string{DailyTaskScopeUserDaily, DailyTaskScopeUserMonthly}, budgetCutoff).Delete(&DailyTaskBudget{})
	result["user_budgets"] = res.RowsAffected
	res = DB.Where("scope IN ? AND period < ?",
		[]string{DailyTaskScopeGlobalDaily, DailyTaskScopeGlobalMonthly, DailyTaskScopeT13Monthly}, globalCutoff).Delete(&DailyTaskBudget{})
	result["global_budgets"] = res.RowsAffected

	return result, nil
}

// DailyTaskBudgetUsageRow 预算占用明细，供后台对账
type DailyTaskBudgetUsageRow struct {
	Scope      string `json:"scope"`
	Period     string `json:"period"`
	UsedAmount int    `json:"used_amount"`
	UpdatedAt  int64  `json:"updated_at"`
}

// ListDailyTaskBudgets 列出预算计数器，供后台查看
func ListDailyTaskBudgets(scopes []string, limit int) ([]*DailyTaskBudgetUsageRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := DB.Model(&DailyTaskBudget{})
	if len(scopes) > 0 {
		q = q.Where("scope IN ?", scopes)
	}
	var rows []*DailyTaskBudget
	if err := q.Order("scope ASC, period DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*DailyTaskBudgetUsageRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, &DailyTaskBudgetUsageRow{
			Scope:      r.Scope,
			Period:     r.Period,
			UsedAmount: r.UsedAmount,
			UpdatedAt:  r.UpdatedAt,
		})
	}
	return out, nil
}

// dailyTaskScopeLimitText 生成上限说明文本，供后台与前端展示
func dailyTaskScopeLimitText(scope string, setting *operation_setting.DailyTaskSetting) string {
	switch scope {
	case DailyTaskScopeUserDaily:
		return fmt.Sprintf("per user per day %d", setting.DailyUserLimit)
	case DailyTaskScopeUserMonthly:
		return fmt.Sprintf("per user per month %d / %d", setting.MonthlyUserLimitFree, setting.MonthlyUserLimitMember)
	case DailyTaskScopeGlobalDaily:
		return fmt.Sprintf("global per day %d", setting.GlobalDailyLimit)
	case DailyTaskScopeGlobalMonthly:
		return fmt.Sprintf("global per month %d", setting.GlobalMonthlyLimit)
	case DailyTaskScopeT13Monthly:
		return fmt.Sprintf("invite line per month %d", setting.T13MonthlyBudget)
	default:
		return ""
	}
}
