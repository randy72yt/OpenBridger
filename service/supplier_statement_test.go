package service

import (
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestBrowserStatementIsSeparateFromVerifiedBills(t *testing.T) {
	truncate(t)
	in := BrowserStatement{Source: "krill_web", KeyLabel: "prefix (fixture)", Window: "Nov 30", ObservedAt: time.Now().Unix(), Count: common.GetPointer(2), Total: "12.4791", Rows: []StatementRow{{Time: "20:32", Model: "m", Amount: "0.159064"}, {Time: "20:33", Model: "m", Amount: "0"}}}
	read := func() (*model.SupplierStatement, error) {
		b, _ := common.Marshal(in)
		return ReadBrowserStatement(strings.NewReader(string(b)), 101)
	}
	first, err := read()
	require.NoError(t, err)
	require.Equal(t, "total_mismatch", first.Status)
	require.Equal(t, "0.159064", first.Sum)
	next, err := read()
	require.NoError(t, err)
	require.Equal(t, first.ID, next.ID)
	var n int64
	require.NoError(t, model.DB.Model(&model.SupplierStatement{}).Where("id = ?", first.ID).Count(&n).Error)
	require.EqualValues(t, 1, n)
	require.NoError(t, model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ?", 101).Count(&n).Error)
	require.Zero(t, n)
	in.Total = "0.1591"
	next, err = read()
	require.NoError(t, err)
	require.Equal(t, "display_only", next.Status)
	*in.Count = 3
	next, err = read()
	require.NoError(t, err)
	require.Equal(t, "incomplete", next.Status)
	in.Rows[1].Amount = ""
	_, err = read()
	require.Error(t, err)
}
