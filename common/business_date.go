package common

import "time"

// BusinessLocation 业务时区。
//
// 日常任务的"每日"边界（任务进度、签到连续天数、上限统计窗口、监控口径）统一按此时区计算。
// 新增任何依赖"今天是哪一天"的逻辑都必须使用本文件，禁止再直接调用 time.Now().Format("2006-01-02")
// —— 服务器本地时区与业务时区不一致时会导致用户看到"提前刷新"或"重复领取"。
//
// 中国自 1991 年起不再使用夏令时，固定 UTC+8，因此时区数据缺失时回退到固定偏移是安全的。
var BusinessLocation = loadBusinessLocation()

func loadBusinessLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return loc
}

// GetBusinessDate 返回给定时间所属的业务日期（YYYY-MM-DD，按业务时区）。
func GetBusinessDate(t time.Time) string {
	return t.In(BusinessLocation).Format("2006-01-02")
}

// GetBusinessMonth 返回给定时间所属的业务月份（YYYY-MM，按业务时区）。
func GetBusinessMonth(t time.Time) string {
	return t.In(BusinessLocation).Format("2006-01")
}

// GetBusinessDayRange 返回业务日期对应的 [start, end) Unix 时间戳区间。
// end 为业务日期的次日零点，用于 SQL 范围过滤。
func GetBusinessDayRange(businessDate string) (int64, int64, error) {
	start, err := time.ParseInLocation("2006-01-02", businessDate, BusinessLocation)
	if err != nil {
		return 0, 0, err
	}
	return start.Unix(), start.AddDate(0, 0, 1).Unix(), nil
}

// GetBusinessMonthRange 返回业务月份对应的 [start, end) Unix 时间戳区间。
func GetBusinessMonthRange(businessMonth string) (int64, int64, error) {
	start, err := time.ParseInLocation("2006-01", businessMonth, BusinessLocation)
	if err != nil {
		return 0, 0, err
	}
	return start.Unix(), start.AddDate(0, 1, 0).Unix(), nil
}

// GetBusinessHourBucket 返回给定时间在业务时区下的小时段位掩码（0-23 位）。
// 用于统计"当日跨了几个小时段"这类活跃跨度指标。
func GetBusinessHourBucket(t time.Time) int64 {
	return int64(1) << uint(t.In(BusinessLocation).Hour())
}

// CountBusinessHourBuckets 返回时间戳列表覆盖的业务小时段数量。
// 相邻时间戳落在同一小时段时只计一次。
func CountBusinessHourBuckets(timestamps []int64) int {
	if len(timestamps) == 0 {
		return 0
	}
	seen := make(map[int64]struct{}, len(timestamps))
	for _, ts := range timestamps {
		seen[GetBusinessHourBucket(time.Unix(ts, 0))] = struct{}{}
	}
	return len(seen)
}
