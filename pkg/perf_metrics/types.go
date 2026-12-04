package perfmetrics

import (
	"sync/atomic"

	"github.com/QuantumNous/new-api/model"
)

type Store interface {
	Record(sample Sample)
	Query(params QueryParams) (QueryResult, error)
}

type Sample struct {
	Model        string
	Group        string
	ChannelId    int
	LatencyMs    int64
	TtftMs       int64
	HasTtft      bool
	Success      bool
	OutputTokens int64
	GenerationMs int64
}

type QueryParams struct {
	Model string
	Group string
	Hours int
	// AllowedGroups restricts both the per-group results and the model summary;
	// nil allows every group.
	AllowedGroups []string
}

// Summary is the request-weighted aggregate over every bucket in the window.
type Summary struct {
	AvgLatencyMs int64   `json:"avg_latency_ms"`
	P50LatencyMs int64   `json:"p50_latency_ms"`
	P95LatencyMs int64   `json:"p95_latency_ms"`
	P99LatencyMs int64   `json:"p99_latency_ms"`
	P50TtftMs    int64   `json:"p50_ttft_ms"`
	P95TtftMs    int64   `json:"p95_ttft_ms"`
	P99TtftMs    int64   `json:"p99_ttft_ms"`
	SuccessRate  float64 `json:"success_rate"`
	AvgTps       float64 `json:"avg_tps"`
}

type BucketPoint struct {
	Ts           int64   `json:"ts"`
	AvgTtftMs    int64   `json:"avg_ttft_ms"`
	P50TtftMs    int64   `json:"p50_ttft_ms"`
	P95TtftMs    int64   `json:"p95_ttft_ms"`
	P99TtftMs    int64   `json:"p99_ttft_ms"`
	AvgLatencyMs int64   `json:"avg_latency_ms"`
	P50LatencyMs int64   `json:"p50_latency_ms"`
	P95LatencyMs int64   `json:"p95_latency_ms"`
	P99LatencyMs int64   `json:"p99_latency_ms"`
	SuccessRate  float64 `json:"success_rate"`
	AvgTps       float64 `json:"avg_tps"`
}

type GroupResult struct {
	Group string `json:"group"`
	// RequestCount stays out of the public payload, matching the model level
	// summary which also hides the traffic volume.
	RequestCount int64         `json:"-"`
	AvgTtftMs    int64         `json:"avg_ttft_ms"`
	P50TtftMs    int64         `json:"p50_ttft_ms"`
	P95TtftMs    int64         `json:"p95_ttft_ms"`
	P99TtftMs    int64         `json:"p99_ttft_ms"`
	AvgLatencyMs int64         `json:"avg_latency_ms"`
	P50LatencyMs int64         `json:"p50_latency_ms"`
	P95LatencyMs int64         `json:"p95_latency_ms"`
	P99LatencyMs int64         `json:"p99_latency_ms"`
	SuccessRate  float64       `json:"success_rate"`
	AvgTps       float64       `json:"avg_tps"`
	Series       []BucketPoint `json:"series"`
}


type QueryResult struct {
	ModelName    string        `json:"model_name"`
	SeriesSchema string        `json:"series_schema"`
	Summary      *Summary      `json:"summary"`
	Series       []BucketPoint `json:"series"`
	WindowStart  int64         `json:"window_start"`
	WindowEnd    int64         `json:"window_end"`
	Groups       []GroupResult `json:"groups"`
}

type SuccessRatePoint struct {
	Ts          int64   `json:"ts"`
	SuccessRate float64 `json:"success_rate"`
}

type ModelSummary struct {
	ModelName           string             `json:"model_name"`
	AvgLatencyMs        int64              `json:"avg_latency_ms"`
	P50LatencyMs        int64              `json:"p50_latency_ms"`
	P95LatencyMs        int64              `json:"p95_latency_ms"`
	P99LatencyMs        int64              `json:"p99_latency_ms"`
	AvgTtftMs           int64              `json:"avg_ttft_ms"`
	P50TtftMs           int64              `json:"p50_ttft_ms"`
	P95TtftMs           int64              `json:"p95_ttft_ms"`
	P99TtftMs           int64              `json:"p99_ttft_ms"`
	SuccessRate         float64            `json:"success_rate"`
	AvgTps              float64            `json:"avg_tps"`
	RecentSuccessSeries []SuccessRatePoint `json:"recent_success_series,omitempty"`
	RequestCount        int64              `json:"-"`
}

type SummaryAllResult struct {
	Summary     *Summary       `json:"summary"`
	WindowStart int64          `json:"window_start"`
	WindowEnd   int64          `json:"window_end"`
	Models      []ModelSummary `json:"models"`
	// RecentSuccessSeries contains up to 24 nonempty hours from the last 7 days,
	// including requested models with no traffic in the summary window.
	RecentSuccessSeries map[string][]SuccessRatePoint `json:"recent_success_series,omitempty"`
}

type bucketKey struct {
	model     string
	group     string
	channelId int
	bucketTs  int64
}


type counters struct {
	requestCount    int64
	successCount    int64
	totalLatencyMs  int64
	ttftSumMs       int64
	ttftCount       int64
	outputTokens    int64
	generationMs    int64
	latencyLe       [model.PerfLatencyBucketCount]int64
	latencyOverflow int64
	ttftLe          [model.PerfTtftBucketCount]int64
	ttftOverflow    int64
}

// add merges another counter set into this one. Cumulative histogram buckets
// are additive, so the merged set keeps describing the same population.
func (c *counters) add(other counters) {
	c.requestCount += other.requestCount
	c.successCount += other.successCount
	c.totalLatencyMs += other.totalLatencyMs
	c.ttftSumMs += other.ttftSumMs
	c.ttftCount += other.ttftCount
	c.outputTokens += other.outputTokens
	c.generationMs += other.generationMs
	c.latencyOverflow += other.latencyOverflow
	c.ttftOverflow += other.ttftOverflow
	for i := range c.latencyLe {
		c.latencyLe[i] += other.latencyLe[i]
	}
	for i := range c.ttftLe {
		c.ttftLe[i] += other.ttftLe[i]
	}
}

type atomicBucket struct {
	requestCount    atomic.Int64
	successCount    atomic.Int64
	totalLatencyMs  atomic.Int64
	ttftSumMs       atomic.Int64
	ttftCount       atomic.Int64
	outputTokens    atomic.Int64
	generationMs    atomic.Int64
	latencyLe       [model.PerfLatencyBucketCount]atomic.Int64
	latencyOverflow atomic.Int64
	ttftLe          [model.PerfTtftBucketCount]atomic.Int64
	ttftOverflow    atomic.Int64
}

func (b *atomicBucket) add(sample Sample) {
	b.requestCount.Add(1)
	if sample.Success {
		b.successCount.Add(1)
	}
	if sample.LatencyMs > 0 {
		b.totalLatencyMs.Add(sample.LatencyMs)
	}
	if sample.LatencyMs >= 0 {
		index := latencyBucketIndex(sample.LatencyMs)
		if index < len(b.latencyLe) {
			for i := index; i < len(b.latencyLe); i++ {
				b.latencyLe[i].Add(1)
			}
		} else {
			b.latencyOverflow.Add(1)
		}
	}
	if sample.HasTtft && sample.TtftMs >= 0 {
		b.ttftSumMs.Add(sample.TtftMs)
		b.ttftCount.Add(1)
		index := ttftBucketIndex(sample.TtftMs)
		if index < len(b.ttftLe) {
			for i := index; i < len(b.ttftLe); i++ {
				b.ttftLe[i].Add(1)
			}
		} else {
			b.ttftOverflow.Add(1)
		}
	}
	if sample.OutputTokens > 0 && sample.GenerationMs > 0 {
		b.outputTokens.Add(sample.OutputTokens)
		b.generationMs.Add(sample.GenerationMs)
	}
}

func (b *atomicBucket) snapshot() counters {
	return counters{
		requestCount:    b.requestCount.Load(),
		successCount:    b.successCount.Load(),
		totalLatencyMs:  b.totalLatencyMs.Load(),
		ttftSumMs:       b.ttftSumMs.Load(),
		ttftCount:       b.ttftCount.Load(),
		outputTokens:    b.outputTokens.Load(),
		generationMs:    b.generationMs.Load(),
		latencyLe:       latencySnapshot(&b.latencyLe),
		latencyOverflow: b.latencyOverflow.Load(),
		ttftLe:          ttftSnapshot(&b.ttftLe),
		ttftOverflow:    b.ttftOverflow.Load(),
	}
}

func (b *atomicBucket) drain() counters {
	return counters{
		requestCount:    b.requestCount.Swap(0),
		successCount:    b.successCount.Swap(0),
		totalLatencyMs:  b.totalLatencyMs.Swap(0),
		ttftSumMs:       b.ttftSumMs.Swap(0),
		ttftCount:       b.ttftCount.Swap(0),
		outputTokens:    b.outputTokens.Swap(0),
		generationMs:    b.generationMs.Swap(0),
		latencyLe:       latencyDrain(&b.latencyLe),
		latencyOverflow: b.latencyOverflow.Swap(0),
		ttftLe:          ttftDrain(&b.ttftLe),
		ttftOverflow:    b.ttftOverflow.Swap(0),
	}
}

func (b *atomicBucket) addCounters(c counters) {
	if c.requestCount != 0 {
		b.requestCount.Add(c.requestCount)
	}
	if c.successCount != 0 {
		b.successCount.Add(c.successCount)
	}
	if c.totalLatencyMs != 0 {
		b.totalLatencyMs.Add(c.totalLatencyMs)
	}
	if c.ttftSumMs != 0 {
		b.ttftSumMs.Add(c.ttftSumMs)
	}
	if c.ttftCount != 0 {
		b.ttftCount.Add(c.ttftCount)
	}
	if c.outputTokens != 0 {
		b.outputTokens.Add(c.outputTokens)
	}
	if c.generationMs != 0 {
		b.generationMs.Add(c.generationMs)
	}
	if c.latencyOverflow != 0 {
		b.latencyOverflow.Add(c.latencyOverflow)
	}
	if c.ttftOverflow != 0 {
		b.ttftOverflow.Add(c.ttftOverflow)
	}
	for i := range b.latencyLe {
		if c.latencyLe[i] != 0 {
			b.latencyLe[i].Add(c.latencyLe[i])
		}
	}
	for i := range b.ttftLe {
		if c.ttftLe[i] != 0 {
			b.ttftLe[i].Add(c.ttftLe[i])
		}
	}
}
