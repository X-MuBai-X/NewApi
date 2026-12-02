package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ============================================================================
// 日常任务赠送 Token —— 数据模型与发放引擎
//
// 设计要点（对应《日常任务赠送 Token 业务分析与风险测算文档》）：
//   1. 任务目录与档位全部落在 DB，后台可视化编辑，版本化，生效时间明确。
//   2. 阶梯任务逐档累加发放，幂等键含 tier_index。
//   3. 系数在"该档达成时刻"计算并快照，后续资格变化不追溯已发档位。
//   4. 上限按最终发放额（含系数）封顶，发放前原子校验；触顶不发放、不扣分、不截断。
//   5. 额度不分账：赠送与付费同处 users.quota，一次 int32 边界校验兜底。
// ============================================================================

// 周期类型
const (
	DailyTaskCycleDaily   = "daily"   // 每日重置
	DailyTaskCycleOnce    = "once"    // 终身一次
	DailyTaskCycleMonthly = "monthly" // 按自然月重置
)

// 达成度量。档位通过 metric + threshold(+threshold2) 描述"怎样算达成"。
const (
	DailyTaskMetricCheckin         = "checkin"          // 当日签到成功
	DailyTaskMetricCallCount       = "call_count"       // 当日成功调用次数
	DailyTaskMetricStreamCount     = "stream_count"     // 当日流式调用次数
	DailyTaskMetricModelDiversity  = "model_diversity"  // 当日使用的模型数（每个模型至少调用 threshold2 次）
	DailyTaskMetricHourBucket      = "hour_bucket"      // 当日跨过的小时段数
	DailyTaskMetricPromptTokens    = "prompt_tokens"    // 当日单次请求的最大 prompt tokens
	DailyTaskMetricFullAttendance  = "full_attendance"  // 计入全勤的其它任务全部达成
	DailyTaskMetricProfileComplete = "profile_complete" // 账号资料完善
	DailyTaskMetricInviteCharge    = "invite_charge"    // 被邀请人完成首充
)

// 任务 ID
const (
	DailyTaskIdCheckin        = "T1"
	DailyTaskIdTodayChat      = "T2"
	DailyTaskIdStream         = "T3"
	DailyTaskIdMultiModel     = "T4"
	DailyTaskIdActiveSpan     = "T5"
	DailyTaskIdFullAttendance = "T6"
	DailyTaskIdProfile        = "T12"
	DailyTaskIdInvite         = "T13"
)

// 预算计数器作用域
const (
	DailyTaskScopeUserDaily    = "user_daily"
	DailyTaskScopeUserMonthly  = "user_monthly"
	DailyTaskScopeGlobalDaily  = "global_daily"
	DailyTaskScopeGlobalMonthly = "global_monthly"
	DailyTaskScopeT13Monthly   = "t13_monthly"
)

// dailyTaskMaxWalletQuota users.quota 在数据库中是 INT 列，最大 2^31-1。
// common.MaxWalletQuota 允许到 2^53-1，但写库会溢出或被截断，发放前必须按 INT 上限校验。
const dailyTaskMaxWalletQuota int64 = 2147483647

// 一次性任务的周期占位符
const dailyTaskOncePeriod = "once"

// dailyTaskRevokeWindowHours 发放后的追回窗口（小时）。
// 文档 §3.7：赠送额度即时到账，但流水保留 24 小时追回标记；
// T13 退款后的追回必须生效，其余情形由风控挂起流程处置。
const dailyTaskRevokeWindowHours = 24

// ErrDailyTaskLimitReached 上限已触顶
var ErrDailyTaskLimitReached = errors.New("daily task quota limit reached")

// ErrDailyTaskNotFound 任务不存在
var ErrDailyTaskNotFound = errors.New("daily task not found")

// ---------------------------------------------------------------------------
// 数据表
// ---------------------------------------------------------------------------

// DailyTaskDefinition 任务定义
//
// IncludeInFull / Enabled 不能带 default 标签：GORM 在字段为零值（false）时会
// 省略该列改用数据库默认值，"不计入全勤"与"停用"恰好都是 false，
// 省略会把它们写成 true——T6 会因此把自己算进全勤判定，形成循环依赖。
type DailyTaskDefinition struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskId        string `json:"task_id" gorm:"type:varchar(64);not null;uniqueIndex:uk_daily_task_def_task_id"`
	Name          string `json:"name" gorm:"type:varchar(64);not null"`
	Description   string `json:"description" gorm:"type:varchar(255);not null;default:''"`
	CycleType     string `json:"cycle_type" gorm:"type:varchar(16);not null"`
	MaxCount      int    `json:"max_count" gorm:"not null"`
	IncludeInFull bool   `json:"include_in_full" gorm:"not null"`
	Enabled       bool   `json:"enabled" gorm:"not null"`
	Sort          int    `json:"sort" gorm:"not null;default:0"`
	Version       int    `json:"version" gorm:"not null;default:1"`
	CreatedAt     int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt     int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskDefinition) TableName() string { return "daily_task_definitions" }

// DailyTaskTier 任务档位。同一任务的档位按 tier_index 升序，条件逐级包含。
type DailyTaskTier struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskId        string `json:"task_id" gorm:"type:varchar(64);not null;uniqueIndex:uk_daily_task_tier"`
	TierIndex     int    `json:"tier_index" gorm:"not null;uniqueIndex:uk_daily_task_tier"`
	Metric        string `json:"metric" gorm:"type:varchar(32);not null"`
	Threshold     int    `json:"threshold" gorm:"not null;default:0"`
	Threshold2    int    `json:"threshold2" gorm:"not null;default:0"`
	Amount        int    `json:"amount" gorm:"not null;default:0"`
	// 七日面额循环存成 JSON 数组字符串，最长约 40 字符。
	// 这里必须用 varchar 而不是 text：MySQL 不允许 TEXT 列带默认值（错误 1101），
	// 带 default 的 text 会让整条迁移在 MySQL 上直接失败。
	AmountCycle   string `json:"amount_cycle" gorm:"type:varchar(255);not null;default:''"`
	UseMultiplier bool   `json:"use_multiplier" gorm:"not null;default:false"`
	CreatedAt     int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt     int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskTier) TableName() string { return "daily_task_tiers" }

// DailyTaskUsage 用户当日调用聚合。由 relay 成功回调增量维护，不扫描日志表。
type DailyTaskUsage struct {
	Id              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int    `json:"user_id" gorm:"not null;uniqueIndex:uk_daily_task_usage"`
	BusinessDate    string `json:"business_date" gorm:"type:varchar(10);not null;uniqueIndex:uk_daily_task_usage"`
	CallCount       int    `json:"call_count" gorm:"not null;default:0"`
	StreamCount     int    `json:"stream_count" gorm:"not null;default:0"`
	HourMask        int64  `json:"hour_mask" gorm:"not null;default:0"`
	MaxPromptTokens int    `json:"max_prompt_tokens" gorm:"not null;default:0"`
	TotalQuota      int    `json:"total_quota" gorm:"not null;default:0"`
	UpdatedAt       int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskUsage) TableName() string { return "daily_task_usages" }

// DailyTaskModelUsage 用户当日每个模型的调用次数
type DailyTaskModelUsage struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId       int    `json:"user_id" gorm:"not null;uniqueIndex:uk_daily_task_model_usage"`
	BusinessDate string `json:"business_date" gorm:"type:varchar(10);not null;uniqueIndex:uk_daily_task_model_usage"`
	ModelName    string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:uk_daily_task_model_usage"`
	CallCount    int    `json:"call_count" gorm:"not null;default:0"`
	UpdatedAt    int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskModelUsage) TableName() string { return "daily_task_model_usages" }

// DailyTaskProgress 用户任务进度。AchievedTier 为已达成的最高档，GrantedTier 为实际发放到的最高档。
//
// 注意：这两列不能带 default 标签。GORM 在字段为零值时会省略该列改用数据库默认值，
// 而"已达第 0 档"与"尚未达成"恰好都是 0 / -1 的边界，遗漏会把已达成的档位写回 -1。
type DailyTaskProgress struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId        int    `json:"user_id" gorm:"not null;uniqueIndex:uk_daily_task_progress"`
	TaskId        string `json:"task_id" gorm:"type:varchar(64);not null;uniqueIndex:uk_daily_task_progress"`
	BusinessDate  string `json:"business_date" gorm:"type:varchar(16);not null;uniqueIndex:uk_daily_task_progress"`
	AchievedTier  int    `json:"achieved_tier" gorm:"not null"`
	GrantedTier   int    `json:"granted_tier" gorm:"not null"`
	ProgressValue int    `json:"progress_value" gorm:"not null;default:0"`
	UpdatedAt     int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskProgress) TableName() string { return "daily_task_progresses" }

// DailyTaskGrant 发放流水。只追加不修改；追回以反向流水记录。
type DailyTaskGrant struct {
	Id                  int     `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId              int     `json:"user_id" gorm:"not null;uniqueIndex:uk_daily_task_grant"`
	TaskId              string  `json:"task_id" gorm:"type:varchar(64);not null;uniqueIndex:uk_daily_task_grant"`
	BusinessDate        string  `json:"business_date" gorm:"type:varchar(16);not null;uniqueIndex:uk_daily_task_grant"`
	TierIndex           int     `json:"tier_index" gorm:"not null;uniqueIndex:uk_daily_task_grant"`
	Seq                 int     `json:"seq" gorm:"not null;default:0;uniqueIndex:uk_daily_task_grant"`
	BaseAmount          int     `json:"base_amount" gorm:"not null"`
	MemberCoefficient   float64 `json:"member_coefficient" gorm:"not null;default:1"`
	NewUserCoefficient  float64 `json:"new_user_coefficient" gorm:"not null;default:1"`
	Amount              int     `json:"amount" gorm:"not null"`
	RefUserId           int     `json:"ref_user_id" gorm:"not null;default:0;index"` // 关联用户（T13 为被邀请人）
	GrantDate           string  `json:"grant_date" gorm:"type:varchar(10);not null;default:'';index"` // 发放的业务日期（与周期字段区分）
	RevocableUntil      int64   `json:"revocable_until" gorm:"bigint;not null;default:0"` // 追回窗口截止时间
	Revoked             bool    `json:"revoked" gorm:"not null;default:false"`
	RevokeReason        string  `json:"revoke_reason" gorm:"type:varchar(64);not null;default:''"`
	CreatedAt           int64   `json:"created_at" gorm:"bigint;index:idx_daily_task_grant_period"`
}

func (DailyTaskGrant) TableName() string { return "daily_task_grants" }

// DailyTaskBudget 全局/个人额度计数器。用条件更新保证跨实例原子性。
type DailyTaskBudget struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Scope      string `json:"scope" gorm:"type:varchar(32);not null;uniqueIndex:uk_daily_task_budget"`
	Period     string `json:"period" gorm:"type:varchar(32);not null;uniqueIndex:uk_daily_task_budget"`
	UsedAmount int    `json:"used_amount" gorm:"not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"bigint"`
}

func (DailyTaskBudget) TableName() string { return "daily_task_budgets" }

// recordDailyTaskUsage 在记录消费日志时同步更新日常任务用量，并异步评估发放。
//
// 用量聚合是同步的（一次调用一次自增，代价极小），档位判定与发放涉及多表事务，
// 放到异步任务里，避免阻塞模型响应链路。
func recordDailyTaskUsage(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if params.SkipDailyTask {
		return
	}
	RecordDailyTaskUsage(userId, params.ModelName, params.PromptTokens, params.IsStream, params.Quota)
	gopool.Go(func() {
		if _, err := GrantDailyTasksForUsage(userId); err != nil {
			common.SysLog(common.LogText("daily task: failed to grant tasks: %s", err.Error()))
		}
	})
}

// ---------------------------------------------------------------------------
// 默认任务目录
// ---------------------------------------------------------------------------

// dailyTaskTierSpec 用于构造默认档位
type dailyTaskTierSpec struct {
	Metric        string
	Threshold     int
	Threshold2    int
	Amount        int
	AmountCycle   []int
	UseMultiplier bool
}

// dailyTaskDefinitionSpec 用于构造默认任务定义
type dailyTaskDefinitionSpec struct {
	TaskId        string
	Name          string
	Description   string
	CycleType     string
	MaxCount      int
	IncludeInFull bool
	Sort          int
	Tiers         []dailyTaskTierSpec
}

// DefaultDailyTaskCatalog 默认任务目录，数值来自业务测算文档 §3.2。
var DefaultDailyTaskCatalog = []dailyTaskDefinitionSpec{
	{
		TaskId: DailyTaskIdCheckin, Name: "每日签到", Description: "当日签到成功一次即可领取",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: true, Sort: 10,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricCheckin, Threshold: 1, Amount: 1500,
			AmountCycle: []int{1200, 1300, 1400, 1500, 1600, 1700, 1800},
		}},
	},
	{
		TaskId: DailyTaskIdTodayChat, Name: "今日对话", Description: "当日成功调用次数阶梯",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: true, Sort: 20,
		Tiers: []dailyTaskTierSpec{
			{Metric: DailyTaskMetricCallCount, Threshold: 1, Amount: 300},
			{Metric: DailyTaskMetricCallCount, Threshold: 5, Amount: 750, UseMultiplier: true},
			{Metric: DailyTaskMetricCallCount, Threshold: 15, Amount: 1500, UseMultiplier: true},
			{Metric: DailyTaskMetricCallCount, Threshold: 40, Amount: 2000, UseMultiplier: true},
		},
	},
	{
		TaskId: DailyTaskIdStream, Name: "流式体验", Description: "当日流式调用次数达到门槛",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: true, Sort: 30,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricStreamCount, Threshold: 8, Amount: 800,
		}},
	},
	{
		TaskId: DailyTaskIdMultiModel, Name: "换模型试试", Description: "当日在至少两个模型上各调用若干次",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: true, Sort: 40,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricModelDiversity, Threshold: 2, Threshold2: 3,
			Amount: 1500, UseMultiplier: true,
		}},
	},
	{
		TaskId: DailyTaskIdActiveSpan, Name: "跨时段活跃", Description: "当日调用跨过若干个不同小时段",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: true, Sort: 50,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricHourBucket, Threshold: 4, Amount: 1000, UseMultiplier: true,
		}},
	},
	{
		TaskId: DailyTaskIdFullAttendance, Name: "当日全勤", Description: "当日完成全部日常任务，长输入额外计入档位",
		CycleType: DailyTaskCycleDaily, MaxCount: 1, IncludeInFull: false, Sort: 60,
		Tiers: []dailyTaskTierSpec{
			{Metric: DailyTaskMetricFullAttendance, Threshold: 0, Amount: 1500, UseMultiplier: true},
			{Metric: DailyTaskMetricPromptTokens, Threshold: 8000, Amount: 1200, UseMultiplier: true},
			{Metric: DailyTaskMetricPromptTokens, Threshold: 24000, Amount: 1500, UseMultiplier: true},
		},
	},
	{
		TaskId: DailyTaskIdProfile, Name: "完善账号资料", Description: "绑定邮箱、设置昵称与密码三项齐备",
		CycleType: DailyTaskCycleOnce, MaxCount: 1, IncludeInFull: false, Sort: 70,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricProfileComplete, Threshold: 1, Amount: 8000,
		}},
	},
	{
		TaskId: DailyTaskIdInvite, Name: "邀请好友完成首充", Description: "被邀请人新注册且首笔支付成功且未退款",
		CycleType: DailyTaskCycleMonthly, MaxCount: 5, IncludeInFull: false, Sort: 80,
		Tiers: []dailyTaskTierSpec{{
			Metric: DailyTaskMetricInviteCharge, Threshold: 1, Amount: 25000,
		}},
	},
}

// InitDailyTaskDefinitions 初始化默认任务目录。只补齐缺失的任务，不覆盖后台已编辑的配置。
func InitDailyTaskDefinitions() error {
	for _, spec := range DefaultDailyTaskCatalog {
		var count int64
		if err := DB.Model(&DailyTaskDefinition{}).
			Where("task_id = ?", spec.TaskId).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		now := common.GetTimestamp()
		def := &DailyTaskDefinition{
			TaskId:        spec.TaskId,
			Name:          spec.Name,
			Description:   spec.Description,
			CycleType:     spec.CycleType,
			MaxCount:      spec.MaxCount,
			IncludeInFull: spec.IncludeInFull,
			Enabled:       true,
			Sort:          spec.Sort,
			Version:       1,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := DB.Create(def).Error; err != nil {
			return err
		}
		tiers := make([]DailyTaskTier, 0, len(spec.Tiers))
		for i, t := range spec.Tiers {
			amountCycle := ""
			if len(t.AmountCycle) > 0 {
				raw, err := json.Marshal(t.AmountCycle)
				if err != nil {
					return err
				}
				amountCycle = string(raw)
			}
			tiers = append(tiers, DailyTaskTier{
				TaskId:        spec.TaskId,
				TierIndex:     i,
				Metric:        t.Metric,
				Threshold:     t.Threshold,
				Threshold2:    t.Threshold2,
				Amount:        t.Amount,
				AmountCycle:   amountCycle,
				UseMultiplier: t.UseMultiplier,
				CreatedAt:     now,
				UpdatedAt:     now,
			})
		}
		if len(tiers) > 0 {
			if err := DB.Create(&tiers).Error; err != nil {
				return err
			}
		}
	}
	// 播种可能补齐了新任务或档位，让前台目录缓存失效。
	InvalidateDailyTaskCatalog()
	return nil
}

// ---------------------------------------------------------------------------
// 任务目录读取
// ---------------------------------------------------------------------------

// DailyTaskCatalogItem 面向前端的任务目录条目
type DailyTaskCatalogItem struct {
	Definition *DailyTaskDefinition `json:"definition"`
	Tiers      []*DailyTaskTier     `json:"tiers"`
}

// GetDailyTaskCatalog 读取全部启用的任务定义及其档位，按 Sort 升序。
func GetDailyTaskCatalog(includeDisabled bool) ([]*DailyTaskCatalogItem, error) {
	var defs []*DailyTaskDefinition
	q := DB.Order("sort ASC, id ASC")
	if !includeDisabled {
		q = q.Where("enabled = ?", true)
	}
	if err := q.Find(&defs).Error; err != nil {
		return nil, err
	}
	if len(defs) == 0 {
		return []*DailyTaskCatalogItem{}, nil
	}
	var tiers []*DailyTaskTier
	if err := DB.Where("task_id IN ?", defTaskIds(defs)).Order("task_id ASC, tier_index ASC").Find(&tiers).Error; err != nil {
		return nil, err
	}
	grouped := make(map[string][]*DailyTaskTier, len(defs))
	for _, t := range tiers {
		grouped[t.TaskId] = append(grouped[t.TaskId], t)
	}
	items := make([]*DailyTaskCatalogItem, 0, len(defs))
	for _, d := range defs {
		items = append(items, &DailyTaskCatalogItem{Definition: d, Tiers: grouped[d.TaskId]})
	}
	return items, nil
}

func defTaskIds(defs []*DailyTaskDefinition) []string {
	ids := make([]string, 0, len(defs))
	for _, d := range defs {
		ids = append(ids, d.TaskId)
	}
	return ids
}

// ---------------------------------------------------------------------------
// 任务目录缓存
//
// 目录是典型的"读多写少"：一次状态请求里评估、发放、状态构建、规则展示
// 要读好几遍目录，而数据库在跨网段部署时每次往返都在几百毫秒量级。
// 这里做一层短 TTL 缓存，后台改目录时主动失效。
// ---------------------------------------------------------------------------

const dailyTaskCatalogCacheTTL = 30 * time.Second

var dailyTaskCatalogCache = struct {
	mu       sync.RWMutex
	items    []*DailyTaskCatalogItem
	loadedAt int64
}{}

// InvalidateDailyTaskCatalog 使任务目录缓存失效。
// 后台修改目录或重新播种后必须调用，否则新配置最长 30 秒才生效。
func InvalidateDailyTaskCatalog() {
	dailyTaskCatalogCache.mu.Lock()
	dailyTaskCatalogCache.items = nil
	dailyTaskCatalogCache.loadedAt = 0
	dailyTaskCatalogCache.mu.Unlock()
}

// GetDailyTaskCatalogCached 读取任务目录，命中缓存时不产生数据库往返。
//
// 只缓存"启用"版本；后台编辑用的完整目录不走缓存，避免把停用任务混进前台视图。
// 返回的条目只读，调用方不得修改其中的结构体字段。
func GetDailyTaskCatalogCached(includeDisabled bool) ([]*DailyTaskCatalogItem, error) {
	if includeDisabled {
		return GetDailyTaskCatalog(true)
	}
	dailyTaskCatalogCache.mu.RLock()
	cached := dailyTaskCatalogCache.items
	fresh := cached != nil && time.Since(time.Unix(dailyTaskCatalogCache.loadedAt, 0)) < dailyTaskCatalogCacheTTL
	dailyTaskCatalogCache.mu.RUnlock()
	if fresh {
		return cached, nil
	}
	items, err := GetDailyTaskCatalog(false)
	if err != nil {
		return nil, err
	}
	dailyTaskCatalogCache.mu.Lock()
	dailyTaskCatalogCache.items = items
	dailyTaskCatalogCache.loadedAt = time.Now().Unix()
	dailyTaskCatalogCache.mu.Unlock()
	return items, nil
}

// dailyTaskProgressKey 进度 / 已发放额度的复合键：任务 ID + 周期。
func dailyTaskProgressKey(taskId, period string) string {
	return taskId + "|" + period
}

// GetDailyTaskProgressMap 批量读取用户在若干周期下的任务进度。
//
// 逐个任务查会产生 N 次数据库往返；这里一次查完再按 key 分发。
func GetDailyTaskProgressMap(userId int, periods []string) (map[string]*DailyTaskProgress, error) {
	result := make(map[string]*DailyTaskProgress)
	if userId <= 0 || len(periods) == 0 {
		return result, nil
	}
	var rows []*DailyTaskProgress
	if err := DB.Where("user_id = ? AND business_date IN ?", userId, periods).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[dailyTaskProgressKey(row.TaskId, row.BusinessDate)] = row
	}
	return result, nil
}

// GetDailyTaskGrantedAmounts 批量读取用户在若干周期下各任务各档位已发放的额度合计。
//
// 键为 taskId|period|tierIndex；状态视图要按档位展示"这一档实际发了多少"。
func GetDailyTaskGrantedAmounts(userId int, periods []string) (map[string]int, error) {
	result := make(map[string]int)
	if userId <= 0 || len(periods) == 0 {
		return result, nil
	}
	type grantedRow struct {
		TaskId       string
		BusinessDate string
		TierIndex    int
		Total        int
	}
	var rows []grantedRow
	err := DB.Model(&DailyTaskGrant{}).
		Select("task_id, business_date, tier_index, COALESCE(SUM(amount), 0) AS total").
		Where("user_id = ? AND business_date IN ? AND revoked = ?", userId, periods, false).
		Group("task_id, business_date, tier_index").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[dailyTaskGrantAmountKey(row.TaskId, row.BusinessDate, row.TierIndex)] = row.Total
	}
	return result, nil
}

// dailyTaskGrantAmountKey 已发放额度的复合键：任务 ID + 周期 + 档位。
func dailyTaskGrantAmountKey(taskId, period string, tierIndex int) string {
	return fmt.Sprintf("%s|%s|%d", taskId, period, tierIndex)
}

// dailyTaskPeriodsFor 收集目录里出现过的全部周期（含当日与当月），用于批量查询。
func dailyTaskPeriodsFor(catalog []*DailyTaskCatalogItem, businessDate, businessMonth string) []string {
	seen := map[string]bool{businessDate: true, businessMonth: true, dailyTaskOncePeriod: true}
	periods := make([]string, 0, 5)
	for _, item := range catalog {
		if item == nil || item.Definition == nil {
			continue
		}
		period := businessDate
		switch item.Definition.CycleType {
		case DailyTaskCycleOnce:
			period = dailyTaskOncePeriod
		case DailyTaskCycleMonthly:
			period = businessMonth
		}
		if !seen[period] {
			seen[period] = true
			periods = append(periods, period)
		}
	}
	periods = append(periods, businessDate, businessMonth, dailyTaskOncePeriod)
	return periods
}

// GetDailyTaskDefinition 按任务 ID 读取定义
func GetDailyTaskDefinition(taskId string) (*DailyTaskDefinition, error) {
	var def DailyTaskDefinition
	if err := DB.Where("task_id = ?", taskId).First(&def).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDailyTaskNotFound
		}
		return nil, err
	}
	return &def, nil
}

// GetDailyTaskTiers 按任务 ID 读取档位
func GetDailyTaskTiers(taskId string) ([]*DailyTaskTier, error) {
	var tiers []*DailyTaskTier
	if err := DB.Where("task_id = ?", taskId).Order("tier_index ASC").Find(&tiers).Error; err != nil {
		return nil, err
	}
	return tiers, nil
}

// ---------------------------------------------------------------------------
// 用量聚合
// ---------------------------------------------------------------------------

// RecordDailyTaskUsage 记录一次成功调用产生的当日用量。
// 由 relay 成功回调触发，只做聚合不发放，避免阻塞模型响应链路。
func RecordDailyTaskUsage(userId int, modelName string, promptTokens int, isStream bool, quota int) {
	if userId <= 0 {
		return
	}
	setting := operation_setting.GetDailyTaskSetting()
	if !setting.Enabled {
		return
	}
	now := time.Now()
	businessDate := common.GetBusinessDate(now)
	hourBit := common.GetBusinessHourBucket(now)
	streamInc := 0
	if isStream {
		streamInc = 1
	}

	usage := &DailyTaskUsage{
		UserId:       userId,
		BusinessDate: businessDate,
		CallCount:    1,
		StreamCount:  streamInc,
		HourMask:     hourBit,
		TotalQuota:   quota,
		UpdatedAt:    common.GetTimestamp(),
	}
	err := DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "business_date"}},
		DoUpdates: clause.Assignments(map[string]any{
			"call_count":   gorm.Expr("call_count + ?", 1),
			"stream_count": gorm.Expr("stream_count + ?", streamInc),
			"hour_mask":    gorm.Expr("hour_mask | ?", hourBit),
			"total_quota":  gorm.Expr("total_quota + ?", quota),
			"updated_at":   gorm.Expr("?", usage.UpdatedAt),
		}),
	}).Create(usage).Error
	if err != nil {
		common.SysLog(common.LogText("daily task: failed to update usage: %s", err.Error()))
		return
	}
	// max_prompt_tokens 只能单调抬升，单独用条件更新避免跨数据库的 GREATEST/MAX 差异
	if promptTokens > 0 {
		DB.Model(&DailyTaskUsage{}).
			Where("user_id = ? AND business_date = ? AND max_prompt_tokens < ?", userId, businessDate, promptTokens).
			Update("max_prompt_tokens", promptTokens)
	}
	if modelName != "" {
		modelUsage := &DailyTaskModelUsage{
			UserId:       userId,
			BusinessDate: businessDate,
			ModelName:    modelName,
			CallCount:    1,
			UpdatedAt:    common.GetTimestamp(),
		}
		DB.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "user_id"}, {Name: "business_date"}, {Name: "model_name"}},
			DoUpdates: clause.Assignments(map[string]any{
				"call_count": gorm.Expr("call_count + ?", 1),
				"updated_at": gorm.Expr("?", modelUsage.UpdatedAt),
			}),
		}).Create(modelUsage)
	}
}

// DailyTaskStats 用户当日用量快照
type DailyTaskStats struct {
	BusinessDate    string
	CallCount       int
	StreamCount     int
	HourBuckets     int
	MaxPromptTokens int
	TotalQuota      int
	ModelCounts     map[string]int
}

// GetDailyTaskStats 读取用户当日用量快照
func GetDailyTaskStats(userId int, businessDate string) (*DailyTaskStats, error) {
	stats := &DailyTaskStats{BusinessDate: businessDate, ModelCounts: map[string]int{}}
	var usage DailyTaskUsage
	err := DB.Where("user_id = ? AND business_date = ?", userId, businessDate).First(&usage).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	stats.CallCount = usage.CallCount
	stats.StreamCount = usage.StreamCount
	stats.MaxPromptTokens = usage.MaxPromptTokens
	stats.TotalQuota = usage.TotalQuota
	stats.HourBuckets = countBits(usage.HourMask)

	var modelUsages []*DailyTaskModelUsage
	if err := DB.Where("user_id = ? AND business_date = ?", userId, businessDate).Find(&modelUsages).Error; err != nil {
		return nil, err
	}
	for _, m := range modelUsages {
		stats.ModelCounts[m.ModelName] = m.CallCount
	}
	return stats, nil
}

// countBits 统计位掩码中置位的个数（小时段数）
func countBits(mask int64) int {
	count := 0
	for mask != 0 {
		count += int(mask & 1)
		mask >>= 1
	}
	return count
}

// ---------------------------------------------------------------------------
// 资格系数
// ---------------------------------------------------------------------------

// DailyTaskCoefficients 用户在某一时刻的资格系数快照
type DailyTaskCoefficients struct {
	MemberCoefficient  float64
	NewUserCoefficient float64
	IsMember           bool
	IsNewUser          bool
}

// GetDailyTaskCoefficients 计算用户当前的资格系数。
// 有效付费卡判定：status='active' AND end_time>now AND source!='admin'，
// 与月顶分档共用同一谓词。
func GetDailyTaskCoefficients(userId int) (*DailyTaskCoefficients, error) {
	setting := operation_setting.GetDailyTaskSetting()
	now := common.GetTimestamp()

	isMember := false
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND source != ?", userId, "active", now, "admin").
		Count(&count).Error; err != nil {
		return nil, err
	}
	isMember = count > 0

	isNewUser := false
	var user User
	if err := DB.Select("id", "created_at").Where("id = ?", userId).First(&user).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	} else if user.CreatedAt > 0 {
		window := int64(setting.NewUserWindowHours) * 3600
		isNewUser = now-user.CreatedAt <= window
	}

	result := &DailyTaskCoefficients{
		MemberCoefficient:  1,
		NewUserCoefficient: 1,
		IsMember:           isMember,
		IsNewUser:          isNewUser,
	}
	if isMember {
		result.MemberCoefficient = setting.MemberCoefficient
	}
	if isNewUser {
		result.NewUserCoefficient = setting.NewUserCoefficient
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// 档位判定
// ---------------------------------------------------------------------------

// DailyTaskTierStatus 单个档位的达成状态
type DailyTaskTierStatus struct {
	TierIndex     int    `json:"tier_index"`
	Metric        string `json:"metric"`
	Threshold     int    `json:"threshold"`
	Threshold2    int    `json:"threshold2"`
	Amount        int    `json:"amount"`
	UseMultiplier bool   `json:"use_multiplier"`
	Achieved      bool   `json:"achieved"`
	Granted       bool   `json:"granted"`
	GrantedAmount int    `json:"granted_amount"`
}

// DailyTaskStatus 单个任务的当日状态
type DailyTaskStatus struct {
	TaskId        string                 `json:"task_id"`
	Name          string                 `json:"name"`
	Description   string                 `json:"description"`
	CycleType     string                 `json:"cycle_type"`
	AchievedTier  int                    `json:"achieved_tier"`
	GrantedTier   int                    `json:"granted_tier"`
	ProgressValue int                    `json:"progress_value"`
	ProgressTarget int                   `json:"progress_target"`
	Tiers         []*DailyTaskTierStatus `json:"tiers"`
}

// DailyTaskUserStatus 用户当日任务状态汇总
type DailyTaskUserStatus struct {
	BusinessDate string               `json:"business_date"`
	TotalEarned  int                  `json:"total_earned"`
	Tasks        []*DailyTaskStatus   `json:"tasks"`
	Limits       *DailyTaskLimitInfo `json:"limits"`
}

// DailyTaskLimitInfo 用户额度上限与剩余
type DailyTaskLimitInfo struct {
	DailyLimit      int `json:"daily_limit"`
	DailyUsed       int `json:"daily_used"`
	MonthlyLimit    int `json:"monthly_limit"`
	MonthlyUsed     int `json:"monthly_used"`
	MonthlyScope    string `json:"monthly_scope"`
	MonthlyReached  bool `json:"monthly_reached"`
	BusinessDate    string `json:"business_date"`
	BusinessMonth   string `json:"business_month"`
}

// metricEvaluator 判定某个度量在用户当前数据下是否达标
type metricEvaluator struct {
	stats        *DailyTaskStats
	checkedIn    bool
	profileReady bool
	// fullAttendance 由其它任务的达成情况推导，构造时填充
	fullAttendance bool
}

func (e *metricEvaluator) met(metric string, threshold, threshold2 int) bool {
	switch metric {
	case DailyTaskMetricCheckin:
		return e.checkedIn
	case DailyTaskMetricCallCount:
		return e.stats.CallCount >= threshold
	case DailyTaskMetricStreamCount:
		return e.stats.StreamCount >= threshold
	case DailyTaskMetricHourBucket:
		return e.stats.HourBuckets >= threshold
	case DailyTaskMetricPromptTokens:
		return e.stats.MaxPromptTokens >= threshold
	case DailyTaskMetricModelDiversity:
		qualified := 0
		for _, c := range e.stats.ModelCounts {
			if c >= threshold2 {
				qualified++
			}
		}
		return qualified >= threshold
	case DailyTaskMetricFullAttendance:
		return e.fullAttendance
	case DailyTaskMetricProfileComplete:
		return e.profileReady
	default:
		return false
	}
}

// evaluateTask 计算任务已达成的最高档位。档位条件逐级包含，因此从低到高连续判定。
func evaluateTask(def *DailyTaskDefinition, tiers []*DailyTaskTier, ev *metricEvaluator) int {
	achieved := -1
	for i, tier := range tiers {
		if !ev.met(tier.Metric, tier.Threshold, tier.Threshold2) {
			break
		}
		achieved = i
	}
	return achieved
}

// ---------------------------------------------------------------------------
// 进度
// ---------------------------------------------------------------------------

// GetDailyTaskProgress 读取用户在指定周期的进度记录
func GetDailyTaskProgress(userId int, taskId, period string) (*DailyTaskProgress, error) {
	var progress DailyTaskProgress
	err := DB.Where("user_id = ? AND task_id = ? AND business_date = ?", userId, taskId, period).
		First(&progress).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &progress, nil
}

// upsertDailyTaskProgress 更新进度记录。
//
// 注意：冲突分支必须写入新值，不能用 gorm.Expr("achieved_tier") 这类自引用表达式
// ——那会生成 achieved_tier = achieved_tier 的空更新。
func upsertDailyTaskProgress(tx *gorm.DB, userId int, taskId, period string, achievedTier, grantedTier, progressValue int) error {
	now := common.GetTimestamp()
	row := &DailyTaskProgress{
		UserId:        userId,
		TaskId:        taskId,
		BusinessDate:  period,
		AchievedTier:  achievedTier,
		GrantedTier:   grantedTier,
		ProgressValue: progressValue,
		UpdatedAt:     now,
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "task_id"}, {Name: "business_date"}},
		DoUpdates: clause.Assignments(map[string]any{
			"achieved_tier":  achievedTier,
			"granted_tier":   grantedTier,
			"progress_value": progressValue,
			"updated_at":     now,
		}),
	}).Create(row).Error
}

// saveDailyTaskProgressIfChanged 仅在达成档位或已发档位发生变化时写库。
//
// 任务中心是轮询型接口，每次 GET 都会触发一次同步评估；
// 若无条件 upsert，每次刷新都要写 8 行，属于纯写放大。
func saveDailyTaskProgressIfChanged(userId int, taskId, period string, achievedTier, grantedTier, progressValue int, prevAchieved, prevGranted int) error {
	if achievedTier == prevAchieved && grantedTier == prevGranted {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return upsertDailyTaskProgress(tx, userId, taskId, period, achievedTier, grantedTier, progressValue)
	})
}

// ---------------------------------------------------------------------------
// 预算计数器
// ---------------------------------------------------------------------------

// reserveDailyTaskBudget 在事务内原子占用预算额度。
// 条件更新保证跨实例不会超发；行不存在时先尝试创建。
func reserveDailyTaskBudget(tx *gorm.DB, scope, period string, amount, limit int) error {
	if amount <= 0 {
		return nil
	}
	if limit <= 0 || amount > limit {
		return ErrDailyTaskLimitReached
	}
	now := common.GetTimestamp()
	res := tx.Model(&DailyTaskBudget{}).
		Where("scope = ? AND period = ? AND used_amount + ? <= ?", scope, period, amount, limit).
		Updates(map[string]any{
			"used_amount": gorm.Expr("used_amount + ?", amount),
			"updated_at":  now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	// 行可能尚不存在
	created := tx.Create(&DailyTaskBudget{
		Scope: scope, Period: period, UsedAmount: amount, UpdatedAt: now,
	})
	if created.Error == nil {
		return nil
	}
	// 并发下已被他人创建，再试一次条件更新
	res = tx.Model(&DailyTaskBudget{}).
		Where("scope = ? AND period = ? AND used_amount + ? <= ?", scope, period, amount, limit).
		Updates(map[string]any{
			"used_amount": gorm.Expr("used_amount + ?", amount),
			"updated_at":  now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrDailyTaskLimitReached
	}
	return nil
}

// releaseDailyTaskBudget 回滚预算占用（发放失败时）
func releaseDailyTaskBudget(tx *gorm.DB, scope, period string, amount int) {
	if amount <= 0 {
		return
	}
	tx.Model(&DailyTaskBudget{}).
		Where("scope = ? AND period = ? AND used_amount >= ?", scope, period, amount).
		Update("used_amount", gorm.Expr("used_amount - ?", amount))
}

// GetDailyTaskBudgetUsed 读取预算占用
func GetDailyTaskBudgetUsed(scope, period string) int {
	var budget DailyTaskBudget
	if err := DB.Where("scope = ? AND period = ?", scope, period).First(&budget).Error; err != nil {
		return 0
	}
	return budget.UsedAmount
}

// ---------------------------------------------------------------------------
// 发放
// ---------------------------------------------------------------------------

// DailyTaskGrantResult 单次发放结果
type DailyTaskGrantResult struct {
	TaskId      string `json:"task_id"`
	TierIndex   int    `json:"tier_index"`
	Amount      int    `json:"amount"`
	BaseAmount  int    `json:"base_amount"`
	MemberCoefficient  float64 `json:"member_coefficient"`
	NewUserCoefficient float64 `json:"new_user_coefficient"`
	Skipped     bool   `json:"skipped"`
	Reason      string `json:"reason"`
}

// GrantDailyTaskTier 发放指定任务的指定档位。
// 幂等键：(user_id, task_id, period, tier_index, seq)。
//
// refUserId 用于 T13：记录被邀请人，使追回可以精确定位到具体被邀请人而不是当月批量扣减。
func GrantDailyTaskTier(userId int, taskId, period string, tier *DailyTaskTier, baseAmount int, coefficients *DailyTaskCoefficients, refUserId int) (*DailyTaskGrantResult, error) {
	setting := operation_setting.GetDailyTaskSetting()
	if baseAmount <= 0 {
		return nil, nil
	}

	amount := baseAmount
	memberCoeff := 1.0
	newUserCoeff := 1.0
	if tier.UseMultiplier {
		memberCoeff = coefficients.MemberCoefficient
		newUserCoeff = coefficients.NewUserCoefficient
		amount = applyDailyTaskCoefficient(baseAmount, memberCoeff, newUserCoeff, setting.MultiplierPrecision)
	}
	if amount <= 0 {
		return &DailyTaskGrantResult{TaskId: taskId, TierIndex: tier.TierIndex, Skipped: true, Reason: "zero amount"}, nil
	}

	// 额度上限一律按「发放当天的业务日 / 业务月」计量，与任务自身的周期无关。
	// 一次性任务（cycle=once）的幂等周期是终身，但它的额度仍要占用当日的个人日顶与全局日线，
	// 否则后台「当日已发放」会漏掉一次性任务，与流水总额对不上账。
	businessDate := common.GetBusinessDate(time.Now())
	businessMonth := common.GetBusinessMonth(time.Now())
	// T13 走独立预算线：不占用个人日顶 / 月顶，也不占用全局日 / 月熔断线（文档 §3.6、§5.4）
	isInvite := taskId == DailyTaskIdInvite
	monthlyLimit := setting.GetMonthlyUserLimit(coefficients.IsMember)
	userDailyKey := fmt.Sprintf("%d:%s", userId, businessDate)
	userMonthlyKey := fmt.Sprintf("%d:%s", userId, businessMonth)

	result := &DailyTaskGrantResult{
		TaskId:             taskId,
		TierIndex:          tier.TierIndex,
		Amount:             amount,
		BaseAmount:         baseAmount,
		MemberCoefficient:  memberCoeff,
		NewUserCoefficient: newUserCoeff,
	}

	err := DB.Transaction(func(tx *gorm.DB) error {
		// 1) 占预算：个人日顶 / 个人月顶 / 全局日线 / 全局月线（T13 走独立线）
		if isInvite {
			if err := reserveDailyTaskBudget(tx, DailyTaskScopeT13Monthly, businessMonth, amount, setting.T13MonthlyBudget); err != nil {
				return err
			}
		} else {
			if err := reserveDailyTaskBudget(tx, DailyTaskScopeUserDaily, userDailyKey, amount, setting.DailyUserLimit); err != nil {
				return err
			}
			if err := reserveDailyTaskBudget(tx, DailyTaskScopeUserMonthly, userMonthlyKey, amount, monthlyLimit); err != nil {
				return err
			}
			if err := reserveDailyTaskBudget(tx, DailyTaskScopeGlobalDaily, businessDate, amount, setting.GlobalDailyLimit); err != nil {
				return err
			}
			if err := reserveDailyTaskBudget(tx, DailyTaskScopeGlobalMonthly, businessMonth, amount, setting.GlobalMonthlyLimit); err != nil {
				return err
			}
		}

		// 2) 写流水（唯一索引兜底幂等）
		seq := 0
		if def, err := GetDailyTaskDefinition(taskId); err == nil && def != nil && def.MaxCount > 1 {
			var used int64
			tx.Model(&DailyTaskGrant{}).
				Where("user_id = ? AND task_id = ? AND business_date = ? AND tier_index = ?", userId, taskId, period, tier.TierIndex).
				Count(&used)
			seq = int(used)
		}
		now := common.GetTimestamp()
		grant := &DailyTaskGrant{
			UserId:             userId,
			TaskId:             taskId,
			BusinessDate:       period,
			TierIndex:          tier.TierIndex,
			Seq:                seq,
			BaseAmount:         baseAmount,
			MemberCoefficient:  memberCoeff,
			NewUserCoefficient: newUserCoeff,
			Amount:             amount,
			RefUserId:          refUserId,
			GrantDate:          businessDate,
			RevocableUntil:     now + int64(dailyTaskRevokeWindowHours)*3600,
			CreatedAt:          now,
		}
		if err := tx.Create(grant).Error; err != nil {
			if isDuplicateKeyError(err) {
				// 已发放过，直接回滚预算占用
				releaseDailyTaskBudget(tx, DailyTaskScopeUserDaily, userDailyKey, amount)
				releaseDailyTaskBudget(tx, DailyTaskScopeUserMonthly, userMonthlyKey, amount)
				releaseDailyTaskBudget(tx, DailyTaskScopeGlobalDaily, businessDate, amount)
				releaseDailyTaskBudget(tx, DailyTaskScopeGlobalMonthly, businessMonth, amount)
				releaseDailyTaskBudget(tx, DailyTaskScopeT13Monthly, businessMonth, amount)
				return errDuplicateGrant
			}
			return err
		}

		// 3) 增加用户额度（int32 上限校验放在 WHERE 条件里，原子生效）
		updateRes := tx.Model(&User{}).
			Where("id = ? AND quota <= ?", userId, dailyTaskMaxWalletQuota-int64(amount)).
			Update("quota", gorm.Expr("quota + ?", amount))
		if updateRes.Error != nil {
			return updateRes.Error
		}
		if updateRes.RowsAffected != 1 {
			return ErrWalletQuotaLimitExceeded
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errDuplicateGrant) {
			return &DailyTaskGrantResult{TaskId: taskId, TierIndex: tier.TierIndex, Skipped: true, Reason: "already granted"}, nil
		}
		return nil, err
	}

	// 事务外刷新缓存
	go func() {
		if err := cacheIncrUserQuota(userId, int64(amount)); err != nil {
			common.SysLog(common.LogText("daily task: failed to update quota cache: %s", err.Error()))
		}
	}()

	RecordLog(userId, LogTypeSystem, common.NewMessage("Daily task reward, task {{task}}, tier {{tier}}, received {{quota}}", map[string]any{
		"task":  taskId,
		"tier":  tier.TierIndex,
		"quota": amount,
	}))
	return result, nil
}

// errDuplicateGrant 内部标记：唯一索引命中，表示该档位已发放过
var errDuplicateGrant = errors.New("daily task grant duplicated")

// applyDailyTaskCoefficient 按系数计算实际发放额，结果向下取整。
func applyDailyTaskCoefficient(base int, memberCoeff, newUserCoeff float64, precision int) int {
	if precision <= 0 {
		precision = 1000000
	}
	value := float64(base) * memberCoeff * newUserCoeff
	scaled := int64(value * float64(precision))
	return int(scaled / int64(precision))
}

// isDuplicateKeyError 判断错误是否为唯一索引冲突。
// GORM 未开启 TranslateError，这里按各数据库的错误文本识别。
func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "unique failed") ||
		strings.Contains(msg, "constraint failed")
}
