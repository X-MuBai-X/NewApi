package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PerfLatencyBucketCount and PerfTtftBucketCount are the number of cumulative
// buckets kept for the latency and the first-token latency respectively.
const (
	PerfLatencyBucketCount = 6
	PerfTtftBucketCount    = 6
)

// PerfLatencyBoundsMs and PerfTtftBoundsMs are the upper bounds of those
// cumulative buckets. A percentile is reported as the upper bound of the
// bucket that contains it, so its resolution is limited by these bounds.
var (
	PerfLatencyBoundsMs = [PerfLatencyBucketCount]int64{100, 300, 1000, 3000, 10000, 30000}
	PerfTtftBoundsMs    = [PerfTtftBucketCount]int64{50, 100, 300, 1000, 3000, 10000}
)

// PerfMetricHistogram stores the cumulative counters of the fixed latency and
// TTFT buckets. Cumulative counters can be merged with a plain SQL SUM, so the
// percentiles survive aggregation across channels, groups and buckets. The two
// overflow counters hold the samples that were above the finest bound, so the
// bucketed population is known exactly.
type PerfMetricHistogram struct {
	LatencyLe100    int64 `gorm:"column:latency_le_100;default:0"`
	LatencyLe300    int64 `gorm:"column:latency_le_300;default:0"`
	LatencyLe1000   int64 `gorm:"column:latency_le_1000;default:0"`
	LatencyLe3000   int64 `gorm:"column:latency_le_3000;default:0"`
	LatencyLe10000  int64 `gorm:"column:latency_le_10000;default:0"`
	LatencyLe30000  int64 `gorm:"column:latency_le_30000;default:0"`
	LatencyOverflow int64 `gorm:"column:latency_overflow;default:0"`
	TtftLe50        int64 `gorm:"column:ttft_le_50;default:0"`
	TtftLe100       int64 `gorm:"column:ttft_le_100;default:0"`
	TtftLe300       int64 `gorm:"column:ttft_le_300;default:0"`
	TtftLe1000      int64 `gorm:"column:ttft_le_1000;default:0"`
	TtftLe3000      int64 `gorm:"column:ttft_le_3000;default:0"`
	TtftLe10000     int64 `gorm:"column:ttft_le_10000;default:0"`
	TtftOverflow    int64 `gorm:"column:ttft_overflow;default:0"`
}

// LatencyCumulative returns the cumulative latency counters ordered by their
// upper bound.
func (h PerfMetricHistogram) LatencyCumulative() []int64 {
	return []int64{h.LatencyLe100, h.LatencyLe300, h.LatencyLe1000, h.LatencyLe3000, h.LatencyLe10000, h.LatencyLe30000}
}

// TtftCumulative returns the cumulative TTFT counters ordered by their upper
// bound.
func (h PerfMetricHistogram) TtftCumulative() []int64 {
	return []int64{h.TtftLe50, h.TtftLe100, h.TtftLe300, h.TtftLe1000, h.TtftLe3000, h.TtftLe10000}
}

// perfHistogramSumSelect keeps the aggregate SQL in sync with the histogram
// columns. The aliases match the column names so the embedded histogram can
// be scanned back.
var perfHistogramSumSelect = []string{
	"SUM(latency_le_100) AS latency_le_100",
	"SUM(latency_le_300) AS latency_le_300",
	"SUM(latency_le_1000) AS latency_le_1000",
	"SUM(latency_le_3000) AS latency_le_3000",
	"SUM(latency_le_10000) AS latency_le_10000",
	"SUM(latency_le_30000) AS latency_le_30000",
	"SUM(latency_overflow) AS latency_overflow",
	"SUM(ttft_le_50) AS ttft_le_50",
	"SUM(ttft_le_100) AS ttft_le_100",
	"SUM(ttft_le_300) AS ttft_le_300",
	"SUM(ttft_le_1000) AS ttft_le_1000",
	"SUM(ttft_le_3000) AS ttft_le_3000",
	"SUM(ttft_le_10000) AS ttft_le_10000",
	"SUM(ttft_overflow) AS ttft_overflow",
}

// PerfMetric stores aggregated relay performance metrics for the model square.
type PerfMetric struct {
	Id        int    `json:"id" gorm:"primaryKey"`
	ModelName string `json:"model_name" gorm:"size:128;uniqueIndex:idx_perf_model_group_channel_bucket,priority:1"`
	Group     string `json:"group" gorm:"column:group;size:64;uniqueIndex:idx_perf_model_group_channel_bucket,priority:2"`
	ChannelId int    `json:"channel_id" gorm:"default:0;uniqueIndex:idx_perf_model_group_channel_bucket,priority:3;index:idx_perf_channel_id"`
	BucketTs  int64  `json:"bucket_ts" gorm:"uniqueIndex:idx_perf_model_group_channel_bucket,priority:4;index:idx_perf_bucket_ts"`
	// RequestCount and the counters below are cumulative over the bucket.
	RequestCount        int64 `json:"-" gorm:"default:0"`
	SuccessCount        int64 `json:"-" gorm:"default:0"`
	TotalLatencyMs      int64 `json:"-" gorm:"default:0"`
	TtftSumMs           int64 `json:"-" gorm:"default:0"`
	TtftCount           int64 `json:"-" gorm:"default:0"`
	OutputTokens        int64 `json:"-" gorm:"default:0"`
	GenerationMs        int64 `json:"-" gorm:"default:0"`
	PerfMetricHistogram `gorm:"embedded" json:"-"`
}

func (PerfMetric) TableName() string {
	return "perf_metrics"
}

// PerfMetricLegacyUniqueIndex is the unique key that predates the channel
// dimension. It must be dropped, otherwise one bucket can only hold a single
// channel's row.
const PerfMetricLegacyUniqueIndex = "idx_perf_model_group_bucket"

func UpsertPerfMetric(metric *PerfMetric) error {
	if metric == nil || metric.RequestCount == 0 {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "model_name"},
			{Name: "group"},
			{Name: "channel_id"},
			{Name: "bucket_ts"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count":    gorm.Expr("perf_metrics.request_count + ?", metric.RequestCount),
			"success_count":    gorm.Expr("perf_metrics.success_count + ?", metric.SuccessCount),
			"total_latency_ms": gorm.Expr("perf_metrics.total_latency_ms + ?", metric.TotalLatencyMs),
			"ttft_sum_ms":      gorm.Expr("perf_metrics.ttft_sum_ms + ?", metric.TtftSumMs),
			"ttft_count":       gorm.Expr("perf_metrics.ttft_count + ?", metric.TtftCount),
			"output_tokens":    gorm.Expr("perf_metrics.output_tokens + ?", metric.OutputTokens),
			"generation_ms":    gorm.Expr("perf_metrics.generation_ms + ?", metric.GenerationMs),
			"latency_le_100":   gorm.Expr("perf_metrics.latency_le_100 + ?", metric.LatencyLe100),
			"latency_le_300":   gorm.Expr("perf_metrics.latency_le_300 + ?", metric.LatencyLe300),
			"latency_le_1000":  gorm.Expr("perf_metrics.latency_le_1000 + ?", metric.LatencyLe1000),
			"latency_le_3000":  gorm.Expr("perf_metrics.latency_le_3000 + ?", metric.LatencyLe3000),
			"latency_le_10000": gorm.Expr("perf_metrics.latency_le_10000 + ?", metric.LatencyLe10000),
			"latency_le_30000": gorm.Expr("perf_metrics.latency_le_30000 + ?", metric.LatencyLe30000),
			"latency_overflow": gorm.Expr("perf_metrics.latency_overflow + ?", metric.LatencyOverflow),
			"ttft_le_50":       gorm.Expr("perf_metrics.ttft_le_50 + ?", metric.TtftLe50),
			"ttft_le_100":      gorm.Expr("perf_metrics.ttft_le_100 + ?", metric.TtftLe100),
			"ttft_le_300":      gorm.Expr("perf_metrics.ttft_le_300 + ?", metric.TtftLe300),
			"ttft_le_1000":     gorm.Expr("perf_metrics.ttft_le_1000 + ?", metric.TtftLe1000),
			"ttft_le_3000":     gorm.Expr("perf_metrics.ttft_le_3000 + ?", metric.TtftLe3000),
			"ttft_le_10000":    gorm.Expr("perf_metrics.ttft_le_10000 + ?", metric.TtftLe10000),
			"ttft_overflow":    gorm.Expr("perf_metrics.ttft_overflow + ?", metric.TtftOverflow),
		}),
	}).Create(metric).Error
}

func GetPerfMetrics(modelName string, group string, startTs int64, endTs int64) ([]PerfMetric, error) {
	var metrics []PerfMetric
	query := DB.Model(&PerfMetric{}).
		Where("model_name = ? AND bucket_ts >= ? AND bucket_ts <= ?", modelName, startTs, endTs)
	if group != "" {
		query = query.Where(commonGroupCol+" = ?", group)
	}
	err := query.Order("bucket_ts ASC").Find(&metrics).Error
	return metrics, err
}

type PerfMetricSummary struct {
	ModelName           string `json:"model_name"`
	RequestCount        int64  `json:"request_count"`
	SuccessCount        int64  `json:"success_count"`
	TotalLatencyMs      int64  `json:"total_latency_ms"`
	TtftSumMs           int64  `json:"ttft_sum_ms"`
	TtftCount           int64  `json:"ttft_count"`
	OutputTokens        int64  `json:"output_tokens"`
	GenerationMs        int64  `json:"generation_ms"`
	PerfMetricHistogram `gorm:"embedded" json:"-"`
}

type PerfMetricSummaryBucket struct {
	ModelName           string `json:"model_name"`
	Group               string `json:"group" gorm:"column:group_name"`
	ChannelId           int    `json:"channel_id"`
	BucketTs            int64  `json:"bucket_ts"`
	RequestCount        int64  `json:"request_count"`
	SuccessCount        int64  `json:"success_count"`
	TotalLatencyMs      int64  `json:"total_latency_ms"`
	TtftSumMs           int64  `json:"ttft_sum_ms"`
	TtftCount           int64  `json:"ttft_count"`
	OutputTokens        int64  `json:"output_tokens"`
	GenerationMs        int64  `json:"generation_ms"`
	PerfMetricHistogram `gorm:"embedded" json:"-"`
}

// PerfMetricChannelSummary aggregates one model/group/channel triple over a
// window.
type PerfMetricChannelSummary struct {
	ModelName           string `json:"model_name"`
	Group               string `json:"group" gorm:"column:group_name"`
	ChannelId           int    `json:"channel_id"`
	RequestCount        int64  `json:"request_count"`
	SuccessCount        int64  `json:"success_count"`
	TotalLatencyMs      int64  `json:"total_latency_ms"`
	TtftSumMs           int64  `json:"ttft_sum_ms"`
	TtftCount           int64  `json:"ttft_count"`
	OutputTokens        int64  `json:"output_tokens"`
	GenerationMs        int64  `json:"generation_ms"`
	PerfMetricHistogram `gorm:"embedded" json:"-"`
}

func perfHistogramSumColumns() string {
	return ", " + strings.Join(perfHistogramSumSelect, ", ")
}

func GetPerfMetricsSummaryAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummary, error) {
	var summaries []PerfMetricSummary
	query := DB.Model(&PerfMetric{}).
		Select("model_name, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(ttft_sum_ms) as ttft_sum_ms, SUM(ttft_count) as ttft_count, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms"+perfHistogramSumColumns()).
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name").
		Having("SUM(request_count) > 0").
		Find(&summaries).Error
	return summaries, err
}

func GetPerfMetricsSummaryBucketsAll(startTs int64, endTs int64, groups []string) ([]PerfMetricSummaryBucket, error) {
	var summaries []PerfMetricSummaryBucket
	query := DB.Model(&PerfMetric{}).
		Select("model_name, "+commonGroupCol+" AS group_name, channel_id, bucket_ts, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(ttft_sum_ms) as ttft_sum_ms, SUM(ttft_count) as ttft_count, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms"+perfHistogramSumColumns()).
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name, " + commonGroupCol + ", channel_id, bucket_ts").
		Having("SUM(request_count) > 0").
		Order("bucket_ts ASC").
		Find(&summaries).Error
	return summaries, err
}

// GetPerfMetricsSummaryChannelsAll aggregates the window per
// model/group/channel so the channel dimension can be reported next to the
// model level aggregates.
func GetPerfMetricsSummaryChannelsAll(startTs int64, endTs int64, groups []string) ([]PerfMetricChannelSummary, error) {
	var summaries []PerfMetricChannelSummary
	query := DB.Model(&PerfMetric{}).
		Select("model_name, "+commonGroupCol+" AS group_name, channel_id, SUM(request_count) as request_count, SUM(success_count) as success_count, SUM(total_latency_ms) as total_latency_ms, SUM(ttft_sum_ms) as ttft_sum_ms, SUM(ttft_count) as ttft_count, SUM(output_tokens) as output_tokens, SUM(generation_ms) as generation_ms"+perfHistogramSumColumns()).
		Where("bucket_ts >= ? AND bucket_ts <= ?", startTs, endTs)
	if groups != nil {
		if len(groups) == 0 {
			return summaries, nil
		}
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	err := query.
		Group("model_name, " + commonGroupCol + ", channel_id").
		Having("SUM(request_count) > 0").
		Order("model_name ASC, channel_id ASC").
		Find(&summaries).Error
	return summaries, err
}

// GetRecentPerfMetricSuccessBuckets reads the latest nonempty hours within
// the supplied history window, independently of the summary's reporting window.
func GetRecentPerfMetricSuccessBuckets(modelName string, startTs int64, endTs int64, groups []string, limit int) ([]PerfMetricSummaryBucket, error) {
	if modelName == "" || limit <= 0 || (groups != nil && len(groups) == 0) {
		return nil, nil
	}
	const hourBucket = "bucket_ts - (bucket_ts % 3600)"
	query := DB.Model(&PerfMetric{}).
		Select("model_name, "+hourBucket+" AS bucket_ts, SUM(request_count) AS request_count, SUM(success_count) AS success_count").
		Where("model_name = ? AND bucket_ts >= ? AND bucket_ts <= ? AND request_count > 0", modelName, startTs, endTs)
	if groups != nil {
		query = query.Where(commonGroupCol+" IN ?", groups)
	}
	var buckets []PerfMetricSummaryBucket
	err := query.Group("model_name, " + hourBucket).
		Order("bucket_ts DESC").Limit(limit).Find(&buckets).Error
	return buckets, err
}

func DeletePerfMetricsBefore(cutoffTs int64) error {
	if cutoffTs <= 0 {
		return nil
	}
	return DB.Where("bucket_ts < ?", cutoffTs).Delete(&PerfMetric{}).Error
}

func PerfMetricStartTime(hours int) int64 {
	if hours <= 0 {
		hours = 24
	}
	return time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
}
