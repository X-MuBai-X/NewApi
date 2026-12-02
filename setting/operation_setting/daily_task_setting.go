package operation_setting

import "github.com/QuantumNous/new-api/setting/config"

// DailyTaskSetting 日常任务赠送 Token 配置
//
// 所有额度类字段的单位都是 Token（1 Token = 1 quota，500,000 Token = $1），
// 与 users.quota 字段保持一致，便于后台直接换算展示。
type DailyTaskSetting struct {
	// 功能总开关。默认关闭，需要运营在灰度验证后手动开启。
	Enabled bool `json:"enabled"`

	// 灰度控制。白名单优先级高于百分比；两者都不命中时按百分比哈希分组。
	//
	// 语义：
	//   - Enabled=false              → 功能整体关闭
	//   - Enabled=true、GrayEnabled=false → 全量开放
	//   - Enabled=true、GrayEnabled=true、GrayPercent=0 → 仅白名单参与（内测阶段）
	//   - Enabled=true、GrayEnabled=true、GrayPercent>0 → 白名单 + 命中百分比的账号
	GrayEnabled    bool `json:"gray_enabled"`
	GrayPercent   int  `json:"gray_percent"`    // 0-100
	WhitelistUsers []int `json:"whitelist_users"` // 始终参与的用户 ID

	// 资格系数
	MemberCoefficient   float64 `json:"member_coefficient"`     // 有效付费月卡用户的奖励倍率
	NewUserCoefficient  float64 `json:"new_user_coefficient"`   // 注册后短时间内的奖励倍率
	NewUserWindowHours  int     `json:"new_user_window_hours"`  // 新用户窗口（小时）
	MultiplierPrecision int     `json:"multiplier_precision"`   // 系数保留小数位（向下取整前）

	// 个人额度上限
	DailyUserLimit         int `json:"daily_user_limit"`          // 个人日顶
	MonthlyUserLimitFree   int `json:"monthly_user_limit_free"`   // 免费用户月顶
	MonthlyUserLimitMember int `json:"monthly_user_limit_member"` // 会员月顶

	// 全局额度上限
	GlobalDailyLimit   int `json:"global_daily_limit"`   // 全局日上限
	GlobalMonthlyLimit int `json:"global_monthly_limit"` // 全局月上限

	// T13 邀请好友完成首充
	T13MonthlyCount  int `json:"t13_monthly_count"`  // 每自然月次数上限
	T13MonthlyBudget int `json:"t13_monthly_budget"` // 全局月度预算（不占用日常任务额度）
	T13DailyCount    int `json:"t13_daily_count"`    // 单个邀请人单日次数上限
	// T13InvitedUserWindowDays 被邀请人注册后多少天内完成首充才计为"新注册用户"。
	// 文档 §3.6 只写了"被邀请人必须是新注册账号"，此处给出可配置的具体口径。
	T13InvitedUserWindowDays int `json:"t13_invited_user_window_days"`

	// 熔断预警阈值
	WarnRatio float64 `json:"warn_ratio"` // 提醒
	HighRatio float64 `json:"high_ratio"` // 高优

	// 防印钞检验参考成本。
	//
	// 后台保存档位时会校验"奖励 ≤ 该行为产生的边际消耗"（文档 §3.3），
	// 门槛或面额被调低时这里决定了成本基准是否仍然成立。
	// 基准取自生产库实测的 deepseek-v4-pro-max 常规问答（2,000 prompt / 500 completion）。
	ReferenceCallCost          int     `json:"reference_call_cost"`            // 参考单次调用消耗（quota）= 2700
	ReferencePromptTokenCost  float64 `json:"reference_prompt_token_cost"`   // 每 prompt token 消耗（quota）= 0.6
	ReferenceCompletionTokens int     `json:"reference_completion_tokens"`   // 参考输出 token 数 = 300
	ReferenceCompletionTokenCost float64 `json:"reference_completion_token_cost"` // 每 completion token 消耗（quota）= 3.0
}

// 默认配置。数值来自《日常任务赠送 Token 业务分析与风险测算文档》§5.4。
var dailyTaskSetting = DailyTaskSetting{
	Enabled: false, // 默认关闭，灰度验证后再开启

	GrayEnabled:  false,
	GrayPercent:  0,
	WhitelistUsers: []int{},

	MemberCoefficient:   2.5,
	NewUserCoefficient:  1.5,
	NewUserWindowHours:  168,
	MultiplierPrecision: 1000000,

	DailyUserLimit:         120000,
	MonthlyUserLimitFree:   500000,
	MonthlyUserLimitMember: 1200000,

	GlobalDailyLimit:   30000000,
	GlobalMonthlyLimit: 900000000,

	T13MonthlyCount:  5,
	T13MonthlyBudget: 200000000,
	T13DailyCount:    2,
	T13InvitedUserWindowDays: 30,

	WarnRatio: 0.7,
	HighRatio: 0.9,

	ReferenceCallCost:            2700,
	ReferencePromptTokenCost:    0.6,
	ReferenceCompletionTokens:   300,
	ReferenceCompletionTokenCost: 3.0,
}

func init() {
	config.GlobalConfig.Register("daily_task_setting", &dailyTaskSetting)
}

// GetDailyTaskSetting 获取日常任务配置
func GetDailyTaskSetting() *DailyTaskSetting {
	return &dailyTaskSetting
}

// IsDailyTaskEnabled 日常任务功能是否已开启
func IsDailyTaskEnabled() bool {
	return dailyTaskSetting.Enabled
}

// IsUserInWhitelist 判断用户是否在灰度白名单中
func IsUserInWhitelist(userId int) bool {
	for _, id := range dailyTaskSetting.WhitelistUsers {
		if id == userId {
			return true
		}
	}
	return false
}

// GetMonthlyUserLimit 返回用户当月可领取的额度上限。
// 会员（含新号+会员）适用更高的一档；判定谓词与会员倍率共用同一份规则。
func (s *DailyTaskSetting) GetMonthlyUserLimit(isMember bool) int {
	if isMember {
		return s.MonthlyUserLimitMember
	}
	return s.MonthlyUserLimitFree
}
