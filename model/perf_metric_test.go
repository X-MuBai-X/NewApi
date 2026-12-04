package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The channel dimension replaced the (model_name, group, bucket_ts) unique
// key. The legacy key must be dropped, otherwise a second channel cannot be
// stored for the same bucket.
func TestPerfMetricChannelDimension(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		assert.NoError(t, sqlDB.Close())
	})
	initCol()

	require.NoError(t, db.AutoMigrate(&PerfMetric{}))
	// Recreate the unique key that predates the channel dimension.
	require.NoError(t, db.Exec("CREATE UNIQUE INDEX "+PerfMetricLegacyUniqueIndex+
		" ON perf_metrics (model_name, `group`, bucket_ts)").Error)
	require.True(t, db.Migrator().HasIndex(&PerfMetric{}, PerfMetricLegacyUniqueIndex))

	require.NoError(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 1, BucketTs: 10, RequestCount: 1,
	}))
	require.Error(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 2, BucketTs: 10, RequestCount: 1,
	}), "the legacy unique key must reject a second channel")

	require.NoError(t, migratePerfMetricIndexes())
	require.False(t, db.Migrator().HasIndex(&PerfMetric{}, PerfMetricLegacyUniqueIndex))

	require.NoError(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 2, BucketTs: 10, RequestCount: 1,
	}))
	// The same channel aggregates into the same row.
	require.NoError(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 2, BucketTs: 10, RequestCount: 4,
	}))

	var rows []PerfMetric
	require.NoError(t, db.Order("channel_id ASC").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, 1, rows[0].ChannelId)
	assert.Equal(t, int64(1), rows[0].RequestCount)
	assert.Equal(t, 2, rows[1].ChannelId)
	assert.Equal(t, int64(5), rows[1].RequestCount)
}

// The cumulative histogram columns must survive the upsert, otherwise the
// percentiles would be lost on the way to the database.
func TestPerfMetricUpsertKeepsTheHistogram(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		assert.NoError(t, sqlDB.Close())
	})
	initCol()
	require.NoError(t, db.AutoMigrate(&PerfMetric{}))

	require.NoError(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 3, BucketTs: 20, RequestCount: 2, SuccessCount: 2,
		TotalLatencyMs: 400, TtftCount: 2, TtftSumMs: 60,
		PerfMetricHistogram: PerfMetricHistogram{
			LatencyLe300:  2,
			LatencyLe1000: 2,
			TtftLe50:      1,
			TtftLe100:     2,
		},
	}))
	require.NoError(t, UpsertPerfMetric(&PerfMetric{
		ModelName: "m", Group: "g", ChannelId: 3, BucketTs: 20, RequestCount: 3, SuccessCount: 1,
		TotalLatencyMs: 900, TtftCount: 1, TtftSumMs: 120,
		PerfMetricHistogram: PerfMetricHistogram{
			LatencyLe300:  2,
			LatencyLe1000: 3,
			LatencyLe3000: 3,
			TtftLe50:      1,
			TtftLe100:     2,
			TtftLe300:     1,
		},
	}))

	var row PerfMetric
	require.NoError(t, db.Where("model_name = ? AND channel_id = ?", "m", 3).First(&row).Error)
	assert.Equal(t, int64(5), row.RequestCount)
	assert.Equal(t, int64(3), row.SuccessCount)
	assert.Equal(t, int64(1300), row.TotalLatencyMs)
	assert.Equal(t, int64(4), row.LatencyLe300)
	assert.Equal(t, int64(5), row.LatencyLe1000)
	assert.Equal(t, int64(3), row.LatencyLe3000)
	assert.Equal(t, int64(2), row.TtftLe50)
	assert.Equal(t, int64(4), row.TtftLe100)
	assert.Equal(t, int64(1), row.TtftLe300)

	summaries, err := GetPerfMetricsSummaryChannelsAll(0, 100, nil)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "m", summaries[0].ModelName)
	assert.Equal(t, "g", summaries[0].Group)
	assert.Equal(t, 3, summaries[0].ChannelId)
	assert.Equal(t, int64(5), summaries[0].RequestCount)
	assert.Equal(t, int64(5), summaries[0].LatencyLe1000)
	assert.Equal(t, int64(4), summaries[0].TtftLe100)
}

// The migration must stay idempotent, the server runs it on every start.
func TestPerfMetricIndexMigrationIsIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		assert.NoError(t, sqlDB.Close())
	})
	initCol()
	require.NoError(t, db.AutoMigrate(&PerfMetric{}))

	require.NoError(t, migratePerfMetricIndexes())
	require.NoError(t, migratePerfMetricIndexes())
	assert.True(t, db.Migrator().HasIndex(&PerfMetric{}, "idx_perf_model_group_channel_bucket"))
}
