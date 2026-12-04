package common

import (
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRequestIdIsUniqueAndTimeOrdered(t *testing.T) {
	const count = 20000
	identifiers := make([]string, 0, count)
	seen := make(map[string]struct{}, count)

	for range count {
		id := NewRequestId()
		parsed, err := uuid.Parse(id)
		require.NoError(t, err)
		assert.Equal(t, uuid.Version(7), parsed.Version())
		assert.Len(t, id, 36)

		_, duplicated := seen[id]
		require.False(t, duplicated, "request id %s was generated twice", id)
		seen[id] = struct{}{}
		identifiers = append(identifiers, id)
	}
}

func TestNewRequestIdSortsByCreationTime(t *testing.T) {
	before := time.Now().Add(-time.Second)
	identifiers := make([]string, 0, 1000)
	for range 1000 {
		identifiers = append(identifiers, NewRequestId())
	}
	after := time.Now().Add(time.Second)

	sort.Strings(identifiers)
	previous := before
	for _, id := range identifiers {
		parsed, err := uuid.Parse(id)
		require.NoError(t, err)
		seconds, nanoseconds := parsed.Time().UnixTime()
		created := time.Unix(seconds, nanoseconds)
		assert.False(t, created.Before(previous), "request id %s sorts before an earlier one", id)
		assert.False(t, created.After(after), "request id %s carries a future timestamp", id)
		previous = created
	}
}
