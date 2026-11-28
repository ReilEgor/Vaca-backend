package dbkit

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	t.Run("up files are ordered by their version", func(t *testing.T) {
		got, err := load(fstest.MapFS{
			"migrations/000010_b.up.sql":   {Data: []byte("B")},
			"migrations/000002_a.up.sql":   {Data: []byte("A")},
			"migrations/000002_a.down.sql": {Data: []byte("ignored")},
		})

		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, []int{2, 10}, []int{got[0].version, got[1].version})
		assert.Equal(t, "A", got[0].sql)
	})

	t.Run("a name without a version is an error", func(t *testing.T) {
		for _, name := range []string{"migrations/init.up.sql", "migrations/v_init.up.sql"} {
			_, err := load(fstest.MapFS{name: {Data: []byte("x")}})

			require.Error(t, err, name)
		}
	})
}
