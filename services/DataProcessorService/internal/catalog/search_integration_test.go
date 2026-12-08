//go:build integration

package catalog

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

// fakeIndex stands in for SearchService: it keeps what was indexed and answers with a fixed order.
type fakeIndex struct {
	indexed map[int64]SearchDocument
	answer  []int64
	err     error
}

func (f *fakeIndex) Index(_ context.Context, documents []SearchDocument) error {
	for _, d := range documents {
		f.indexed[d.ID] = d
	}
	return nil
}

func (f *fakeIndex) Match(_ context.Context, _ string, _ int) ([]int64, error) {
	return f.answer, f.err
}

func TestSearchThroughTheIndex(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	add := func(title, location string) int64 {
		v, ok := Normalize(outPkg.Vacancy{
			Title: title, Company: title, Location: location, Requirements: "golang",
			Link: "https://jobs.dou.ua/" + url.PathEscape(title),
		}, Rates{UAHPerUSD: 40, EURToUSD: 1.1})
		require.True(t, ok)
		id, err := store.Create(ctx, v, "")
		require.NoError(t, err)
		return id
	}
	kyiv := add("Go developer", "Kyiv")
	lviv := add("Backend engineer", "Lviv")
	other := add("Golang lead", "Kyiv")

	index := &fakeIndex{indexed: map[int64]SearchDocument{}}
	store.UseSearcher(index)
	_, count, err := store.indexChanged(ctx, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, 3, count, "the first pass sends every vacancy")
	assert.Equal(t, []string{"Go"}, index.indexed[kyiv].Skills)

	// The index decides which vacancies match and in what order; the catalog filters and pages.
	index.answer = []int64{other, lviv, kyiv, 999}
	found, total, err := store.Search(ctx, Filter{Query: "golang", Status: "active", Limit: 10})
	require.NoError(t, err)
	assert.EqualValues(t, 3, total, "an identifier the catalog does not know is dropped")
	assert.Equal(t, []int64{other, lviv, kyiv}, ids(found))

	found, total, err = store.Search(ctx, Filter{Query: "golang", Location: "Kyiv", Status: "active", Limit: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	assert.Equal(t, []int64{other}, ids(found))

	// No match in the index means no results, not a fallback.
	index.answer = nil
	found, _, err = store.Search(ctx, Filter{Query: "rust", Status: "active", Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, found)

	// When the index does not answer, PostgreSQL searches instead.
	index.err = errors.New("unavailable")
	found, _, err = store.Search(ctx, Filter{Query: "lead", Status: "active", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, []int64{other}, ids(found))

	// A later pass sends only what changed.
	_, count, err = store.indexChanged(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Zero(t, count)
}

func ids(items []Item) []int64 {
	out := make([]int64, 0, len(items))
	for _, i := range items {
		out = append(out, i.ID)
	}
	return slices.Clip(out)
}
