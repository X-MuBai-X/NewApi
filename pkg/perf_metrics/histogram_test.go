package perfmetrics

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
)

// The cumulative buckets must line up with the documented bounds, otherwise
// the reported percentiles would silently drift.
func TestLatencyBucketBoundaries(t *testing.T) {
	assert.Equal(t, []int64{100, 300, 1000, 3000, 10000, 30000}, []int64(model.PerfLatencyBoundsMs[:]))
	assert.Equal(t, []int64{50, 100, 300, 1000, 3000, 10000}, []int64(model.PerfTtftBoundsMs[:]))
}

func TestLatencyBucketsAreCumulative(t *testing.T) {
	bucket := &atomicBucket{}
	bucket.add(Sample{LatencyMs: 50})
	bucket.add(Sample{LatencyMs: 150})
	bucket.add(Sample{LatencyMs: 2000})
	bucket.add(Sample{LatencyMs: 45000})

	snapshot := bucket.snapshot()
	assert.Equal(t, int64(1), snapshot.latencyLe[0])
	assert.Equal(t, int64(2), snapshot.latencyLe[1])
	assert.Equal(t, int64(2), snapshot.latencyLe[2])
	assert.Equal(t, int64(3), snapshot.latencyLe[3])
	assert.Equal(t, int64(3), snapshot.latencyLe[4])
	assert.Equal(t, int64(3), snapshot.latencyLe[5])
	assert.Equal(t, int64(1), snapshot.latencyOverflow)
	assert.Equal(t, int64(4), latencyPopulation(snapshot))
}

func TestTtftBucketsAreCumulative(t *testing.T) {
	bucket := &atomicBucket{}
	bucket.add(Sample{LatencyMs: 500, TtftMs: 20, HasTtft: true})
	bucket.add(Sample{LatencyMs: 500, TtftMs: 400, HasTtft: true})
	bucket.add(Sample{LatencyMs: 500, TtftMs: 40000, HasTtft: true})

	snapshot := bucket.snapshot()
	assert.Equal(t, int64(1), snapshot.ttftLe[0])
	assert.Equal(t, int64(1), snapshot.ttftLe[1])
	assert.Equal(t, int64(1), snapshot.ttftLe[2])
	assert.Equal(t, int64(2), snapshot.ttftLe[3])
	assert.Equal(t, int64(2), snapshot.ttftLe[4])
	assert.Equal(t, int64(2), snapshot.ttftLe[5])
	assert.Equal(t, int64(1), snapshot.ttftOverflow)
	assert.Equal(t, int64(3), ttftPopulation(snapshot))
}

func TestPercentilesUseTheBucketedPopulation(t *testing.T) {
	value := counters{requestCount: 100}
	// 50 samples below 100ms, 40 below 1000ms, 5 below 10000ms and 5 above
	// the finest bound.
	value.latencyLe = [model.PerfLatencyBucketCount]int64{50, 50, 90, 90, 95, 95}
	value.latencyOverflow = 5

	p50, p95, p99 := latencyPercentiles(value)
	assert.Equal(t, int64(100), p50)
	assert.Equal(t, int64(10000), p95)
	assert.Equal(t, int64(30000), p99)
}

// Rows that were written before the histogram existed carry no bucket data, so
// they must not report a made up percentile.
func TestPercentilesAreAbsentWithoutHistogramData(t *testing.T) {
	value := counters{requestCount: 100, successCount: 100, ttftCount: 100}

	p50, p95, p99 := latencyPercentiles(value)
	assert.Zero(t, p50)
	assert.Zero(t, p95)
	assert.Zero(t, p99)

	t50, t95, t99 := ttftPercentiles(value)
	assert.Zero(t, t50)
	assert.Zero(t, t95)
	assert.Zero(t, t99)
}

func TestHistogramRoundTripThroughTheStoredColumns(t *testing.T) {
	value := counters{requestCount: 3, ttftCount: 2}
	value.latencyLe = [model.PerfLatencyBucketCount]int64{1, 2, 3, 3, 3, 3}
	value.latencyOverflow = 1
	value.ttftLe = [model.PerfTtftBucketCount]int64{1, 2, 2, 2, 2, 2}
	value.ttftOverflow = 1

	restored := countersOfHistogram(histogramOf(value))
	assert.Equal(t, value.latencyLe, restored.latencyLe)
	assert.Equal(t, value.latencyOverflow, restored.latencyOverflow)
	assert.Equal(t, value.ttftLe, restored.ttftLe)
	assert.Equal(t, value.ttftOverflow, restored.ttftOverflow)
}

func TestMergedCountersKeepTheHistogram(t *testing.T) {
	first := counters{requestCount: 2}
	first.latencyLe = [model.PerfLatencyBucketCount]int64{2, 2, 2, 2, 2, 2}
	second := counters{requestCount: 3}
	second.latencyLe = [model.PerfLatencyBucketCount]int64{3, 3, 3, 3, 3, 3}
	second.latencyOverflow = 1

	merged := first
	merged.add(second)
	assert.Equal(t, int64(5), merged.requestCount)
	assert.Equal(t, int64(5), merged.latencyLe[3])
	assert.Equal(t, int64(5), merged.latencyLe[5])
	assert.Equal(t, int64(1), merged.latencyOverflow)
	assert.Equal(t, int64(6), latencyPopulation(merged))
}
