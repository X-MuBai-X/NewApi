package perfmetrics

import (
	"math"
	"sync/atomic"

	"github.com/QuantumNous/new-api/model"
)

// latencyBucketIndex returns the index of the first cumulative latency bucket
// whose upper bound covers the value, or the bucket count when the value is
// above every bound.
func latencyBucketIndex(value int64) int {
	return bucketIndex(value, model.PerfLatencyBoundsMs[:])
}

// ttftBucketIndex returns the index of the first cumulative TTFT bucket whose
// upper bound covers the value, or the bucket count when the value is above
// every bound.
func ttftBucketIndex(value int64) int {
	return bucketIndex(value, model.PerfTtftBoundsMs[:])
}

func bucketIndex(value int64, bounds []int64) int {
	for i, bound := range bounds {
		if value <= bound {
			return i
		}
	}
	return len(bounds)
}

func latencySnapshot(values *[model.PerfLatencyBucketCount]atomic.Int64) [model.PerfLatencyBucketCount]int64 {
	var out [model.PerfLatencyBucketCount]int64
	for i := range values {
		out[i] = values[i].Load()
	}
	return out
}

func latencyDrain(values *[model.PerfLatencyBucketCount]atomic.Int64) [model.PerfLatencyBucketCount]int64 {
	var out [model.PerfLatencyBucketCount]int64
	for i := range values {
		out[i] = values[i].Swap(0)
	}
	return out
}

func ttftSnapshot(values *[model.PerfTtftBucketCount]atomic.Int64) [model.PerfTtftBucketCount]int64 {
	var out [model.PerfTtftBucketCount]int64
	for i := range values {
		out[i] = values[i].Load()
	}
	return out
}

func ttftDrain(values *[model.PerfTtftBucketCount]atomic.Int64) [model.PerfTtftBucketCount]int64 {
	var out [model.PerfTtftBucketCount]int64
	for i := range values {
		out[i] = values[i].Swap(0)
	}
	return out
}

// percentileFromCumulative estimates a percentile out of the cumulative bucket
// counters. population is the number of bucketed samples, so a population that
// was never bucketed (for example rows written before the histogram existed)
// reports no percentile at all instead of a fabricated one. The reported value
// is the upper bound of the bucket that contains the percentile; samples above
// the finest bound are reported as that bound.
func percentileFromCumulative(cumulative []int64, bounds []int64, population int64, quantile float64) int64 {
	if population <= 0 || quantile <= 0 || len(cumulative) == 0 || len(bounds) == 0 {
		return 0
	}
	target := quantile * float64(population)
	for i, count := range cumulative {
		if float64(count) >= target {
			return bounds[i]
		}
	}
	return bounds[len(bounds)-1]
}

// latencyPopulation returns the number of samples that were bucketed for the
// latency histogram.
func latencyPopulation(value counters) int64 {
	return value.latencyLe[len(value.latencyLe)-1] + value.latencyOverflow
}

// ttftPopulation returns the number of samples that were bucketed for the
// first token latency histogram.
func ttftPopulation(value counters) int64 {
	return value.ttftLe[len(value.ttftLe)-1] + value.ttftOverflow
}

// latencyPercentiles returns the p50/p95/p99 latency of the counter set.
func latencyPercentiles(value counters) (int64, int64, int64) {
	cumulative := value.latencyLe[:]
	bounds := model.PerfLatencyBoundsMs[:]
	population := latencyPopulation(value)
	return percentileFromCumulative(cumulative, bounds, population, 0.50),
		percentileFromCumulative(cumulative, bounds, population, 0.95),
		percentileFromCumulative(cumulative, bounds, population, 0.99)
}

// ttftPercentiles returns the p50/p95/p99 first token latency of the counter
// set. It is based on the samples that reported a first token latency.
func ttftPercentiles(value counters) (int64, int64, int64) {
	cumulative := value.ttftLe[:]
	bounds := model.PerfTtftBoundsMs[:]
	population := ttftPopulation(value)
	return percentileFromCumulative(cumulative, bounds, population, 0.50),
		percentileFromCumulative(cumulative, bounds, population, 0.95),
		percentileFromCumulative(cumulative, bounds, population, 0.99)
}

// histogramOf converts the in-memory counters into the cumulative columns
// stored on perf_metrics.
func histogramOf(value counters) model.PerfMetricHistogram {
	return model.PerfMetricHistogram{
		LatencyLe100:    value.latencyLe[0],
		LatencyLe300:    value.latencyLe[1],
		LatencyLe1000:   value.latencyLe[2],
		LatencyLe3000:   value.latencyLe[3],
		LatencyLe10000:  value.latencyLe[4],
		LatencyLe30000:  value.latencyLe[5],
		LatencyOverflow: value.latencyOverflow,
		TtftLe50:        value.ttftLe[0],
		TtftLe100:       value.ttftLe[1],
		TtftLe300:       value.ttftLe[2],
		TtftLe1000:      value.ttftLe[3],
		TtftLe3000:      value.ttftLe[4],
		TtftLe10000:     value.ttftLe[5],
		TtftOverflow:    value.ttftOverflow,
	}
}

// countersOfHistogram rebuilds the cumulative counters of a stored row.
func countersOfHistogram(histogram model.PerfMetricHistogram) counters {
	return counters{
		latencyLe: [model.PerfLatencyBucketCount]int64{
			histogram.LatencyLe100,
			histogram.LatencyLe300,
			histogram.LatencyLe1000,
			histogram.LatencyLe3000,
			histogram.LatencyLe10000,
			histogram.LatencyLe30000,
		},
		latencyOverflow: histogram.LatencyOverflow,
		ttftLe: [model.PerfTtftBucketCount]int64{
			histogram.TtftLe50,
			histogram.TtftLe100,
			histogram.TtftLe300,
			histogram.TtftLe1000,
			histogram.TtftLe3000,
			histogram.TtftLe10000,
		},
		ttftOverflow: histogram.TtftOverflow,
	}
}

// histogramColumnCount guards the fixed-size histogram columns against the
// bucket bounds drifting apart.
const histogramColumnCount = model.PerfLatencyBucketCount + model.PerfTtftBucketCount

// summarizeCounters renders one counter set into the shared summary shape.
func summarizeCounters(total counters) *Summary {
	if total.requestCount <= 0 {
		return nil
	}
	p50Latency, p95Latency, p99Latency := latencyPercentiles(total)
	p50Ttft, p95Ttft, p99Ttft := ttftPercentiles(total)
	return &Summary{
		AvgLatencyMs: avg(total.totalLatencyMs, total.requestCount),
		P50LatencyMs: p50Latency,
		P95LatencyMs: p95Latency,
		P99LatencyMs: p99Latency,
		P50TtftMs:    p50Ttft,
		P95TtftMs:    p95Ttft,
		P99TtftMs:    p99Ttft,
		SuccessRate:  math.Round(successRate(total)*100) / 100,
		AvgTps:       math.Round(avgTps(total)*100) / 100,
	}
}
