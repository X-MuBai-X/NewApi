package perfmetrics

import (
	"math"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// ChannelSummary reports the performance of one model/group/channel triple.
// It carries the request counters, so it is only exposed to administrators.
type ChannelSummary struct {
	ModelName    string  `json:"model_name"`
	Group        string  `json:"group"`
	ChannelId    int     `json:"channel_id"`
	ChannelName  string  `json:"channel_name"`
	RequestCount int64   `json:"request_count"`
	SuccessCount int64   `json:"success_count"`
	AvgLatencyMs int64   `json:"avg_latency_ms"`
	P50LatencyMs int64   `json:"p50_latency_ms"`
	P95LatencyMs int64   `json:"p95_latency_ms"`
	P99LatencyMs int64   `json:"p99_latency_ms"`
	AvgTtftMs    int64   `json:"avg_ttft_ms"`
	P50TtftMs    int64   `json:"p50_ttft_ms"`
	P95TtftMs    int64   `json:"p95_ttft_ms"`
	P99TtftMs    int64   `json:"p99_ttft_ms"`
	SuccessRate  float64 `json:"success_rate"`
	AvgTps       float64 `json:"avg_tps"`
}

// channelSummaryKey identifies one row of the channel breakdown.
type channelSummaryKey struct {
	model     string
	group     string
	channelId int
}

// QueryChannels reports the performance of every channel that served the
// requested model. An empty model reports the breakdown of every model.
func QueryChannels(params QueryParams) ([]ChannelSummary, error) {
	startTs, endTs := queryWindow(time.Now(), params.Hours)
	allowedGroups := allowedGroupSet(params.AllowedGroups)
	aggregated := map[channelSummaryKey]counters{}

	if params.Model != "" {
		merged, err := collectBuckets(params, startTs, endTs, allowedGroups)
		if err != nil {
			return nil, err
		}
		for key, value := range merged {
			if value.requestCount == 0 {
				continue
			}
			mergeChannelSummary(aggregated, channelSummaryKey{
				model:     key.model,
				group:     key.group,
				channelId: key.channelId,
			}, value)
		}
		return renderChannelSummaries(aggregated), nil
	}

	rows, err := model.GetPerfMetricsSummaryChannelsAll(startTs, endTs, params.AllowedGroups)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		value := counters{
			requestCount:   row.RequestCount,
			successCount:   row.SuccessCount,
			totalLatencyMs: row.TotalLatencyMs,
			ttftSumMs:      row.TtftSumMs,
			ttftCount:      row.TtftCount,
			outputTokens:   row.OutputTokens,
			generationMs:   row.GenerationMs,
		}
		value.add(countersOfHistogram(row.PerfMetricHistogram))
		mergeChannelSummary(aggregated, channelSummaryKey{
			model:     row.ModelName,
			group:     row.Group,
			channelId: row.ChannelId,
		}, value)
	}

	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		if allowedGroups != nil {
			if _, ok := allowedGroups[k.group]; !ok {
				return true
			}
		}
		snap := value.(*atomicBucket).snapshot()
		if snap.requestCount == 0 {
			return true
		}
		mergeChannelSummary(aggregated, channelSummaryKey{
			model:     k.model,
			group:     k.group,
			channelId: k.channelId,
		}, snap)
		return true
	})

	return renderChannelSummaries(aggregated), nil
}

func mergeChannelSummary(aggregated map[channelSummaryKey]counters, key channelSummaryKey, value counters) {
	current := aggregated[key]
	current.add(value)
	aggregated[key] = current
}

func renderChannelSummaries(aggregated map[channelSummaryKey]counters) []ChannelSummary {
	keys := make([]channelSummaryKey, 0, len(aggregated))
	for key := range aggregated {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].model != keys[j].model {
			return keys[i].model < keys[j].model
		}
		if keys[i].channelId != keys[j].channelId {
			return keys[i].channelId < keys[j].channelId
		}
		return keys[i].group < keys[j].group
	})
	summaries := make([]ChannelSummary, 0, len(keys))
	names := map[int]string{}
	for _, key := range keys {
		value := aggregated[key]
		p50Latency, p95Latency, p99Latency := latencyPercentiles(value)
		p50Ttft, p95Ttft, p99Ttft := ttftPercentiles(value)
		summaries = append(summaries, ChannelSummary{
			ModelName:    key.model,
			Group:        key.group,
			ChannelId:    key.channelId,
			ChannelName:  channelName(names, key.channelId),
			RequestCount: value.requestCount,
			SuccessCount: value.successCount,
			AvgLatencyMs: avg(value.totalLatencyMs, value.requestCount),
			P50LatencyMs: p50Latency,
			P95LatencyMs: p95Latency,
			P99LatencyMs: p99Latency,
			AvgTtftMs:    avg(value.ttftSumMs, value.ttftCount),
			P50TtftMs:    p50Ttft,
			P95TtftMs:    p95Ttft,
			P99TtftMs:    p99Ttft,
			SuccessRate:  math.Round(successRate(value)*100) / 100,
			AvgTps:       math.Round(avgTps(value)*100) / 100,
		})
	}
	return summaries
}

// channelName resolves the display name of a channel once per breakdown.
func channelName(names map[int]string, channelId int) string {
	if channelId <= 0 {
		return ""
	}
	if name, ok := names[channelId]; ok {
		return name
	}
	name := ""
	if channel, err := model.CacheGetChannel(channelId); err == nil {
		name = channel.Name
	}
	names[channelId] = name
	return name
}
