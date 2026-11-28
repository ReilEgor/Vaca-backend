package catalog

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

type saver struct{ err error }

func (s saver) SaveRun(context.Context, outPkg.ScrapeRun) error { return s.err }

func TestHandleRun(t *testing.T) {
	ctx := context.Background()

	require.NoError(t, handleRun(ctx, []byte(`{"source":"dou.ua"}`), saver{}))
	require.ErrorIs(t, handleRun(ctx, []byte(`[`), saver{}), ErrInvalidInput, "garbage is not requeued")
	err := handleRun(ctx, []byte(`{}`), saver{err: errors.New("db down")})
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrInvalidInput)
}
