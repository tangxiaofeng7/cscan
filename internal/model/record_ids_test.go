package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRecordSelectionBeforeStorage(t *testing.T) {
	const first = "abcdef000000000000000001"
	const second = "abcdef000000000000000002"
	ids, err := ParseRecordIDs([]string{second, strings.ToUpper(first)})
	require.NoError(t, err)
	require.Equal(t, second, ids[0].Hex())
	require.Equal(t, first, ids[1].Hex())

	// Invalid selections must fail without even a collection handle.
	v, d := new(VulModel), new(DirScanResultModel)
	ctx := t.Context()
	for _, invalid := range []string{"", "broken", primitive.NilObjectID.Hex()} {
		_, err := v.Delete(ctx, invalid)
		require.ErrorIs(t, err, ErrInvalidRecordIDs)
		require.ErrorIs(t, d.Delete(ctx, invalid), ErrInvalidDirectoryIDs)
	}
	for _, bad := range [][]string{nil, {}, {first, "broken"}, {first, primitive.NilObjectID.Hex()}, {first, strings.ToUpper(first)}} {
		_, err := v.BatchDelete(ctx, bad)
		require.ErrorIs(t, err, ErrInvalidRecordIDs)
		_, err = d.DeleteByIds(ctx, bad)
		require.ErrorIs(t, err, ErrInvalidDirectoryIDs)
		_, err = v.RecordDisposition(ctx, bad, VulStatusFixed, RiskDisposition{}, time.Now())
		require.ErrorIs(t, err, ErrInvalidRecordIDs)
	}
}
