package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

type dddaiFixtureTransport struct{ body string }

func (f *dddaiFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != defaultUpstreamUsageLogPath || r.Header.Get("Authorization") != "Bearer fixture-dddai" {
		return nil, fmt.Errorf("unexpected request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.body)), Header: http.Header{}}, nil
}
func TestDDDaiWindowAndReviewReasons(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("OB_SUPPLIER_STATEMENTS_DIR", dir)
	const channel = 987412
	ch := model.Channel{Id: channel, Key: "fixture-dddai"}
	key := supplierKeyRef(ch.Key)
	endpoint, _ := url.Parse("https://api.dddai.dev/api/log/token")
	transport := &dddaiFixtureTransport{}
	client := &upstreamUsageLogClient{ctx: ctx, key: ch.Key, endpoint: endpoint, client: &http.Client{Transport: transport}}
	row := func(i int) string {
		return fmt.Sprintf(`{"user_id":7,"token_id":10,"type":2,"request_id":"dddai-%d","model_name":"m","group":"g","created_at":%d,"quota":"0.000000123456789123","prompt_tokens":14,"completion_tokens":5,"cache_read_tokens":0}`, i, i)
	}
	save := func(through int, rows ...string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "987412-"+key+".dddai.json"), []byte(fmt.Sprintf(`{"source":"dddai_web","channel_id":987412,"key_ref":%q,"token_id":10,"account_id":7,"since":1,"through":%d,"observed_at":%d,"account_rows":%d,"charge_count":%d,"rows":[%s]}`, key, through, through+7200, len(rows), len(rows), strings.Join(rows, ","))), 0600))
	}
	setAnchor := func(rows ...string) { transport.body = `{"success":true,"data":[` + strings.Join(rows, ",") + `]}` }
	setAnchor(row(101), row(205))
	save(200, row(101))
	through, err := importDDDaiStatement(ctx, client, channel, 1, 0, 7400)
	require.NoError(t, err)
	require.EqualValues(t, 200, through)
	save(300, row(101), row(205))
	_, err = importDDDaiStatement(ctx, client, channel, 1, 200, 7500)
	require.NoError(t, err)
	_, err = importDDDaiStatement(ctx, client, channel, 1, 300, 7500)
	require.NoError(t, err)
	save(300, row(101))
	_, err = importDDDaiStatement(ctx, client, channel, 1, 200, 7500)
	require.ErrorContains(t, err, "disagrees")
	save(300, row(101), row(101))
	_, err = importDDDaiStatement(ctx, client, channel, 1, 200, 7500)
	require.ErrorContains(t, err, "duplicate")
	save(300, row(101), row(205))
	setAnchor(strings.Replace(row(101), `"user_id":7`, `"user_id":8`, 1))
	_, err = importDDDaiStatement(ctx, client, channel, 1, 200, 7500)
	require.ErrorContains(t, err, "another supplier account")
	setAnchor(strings.Replace(row(101), `"token_id":10`, `"token_id":11`, 1))
	_, err = importDDDaiStatement(ctx, client, channel, 1, 200, 7500)
	require.ErrorContains(t, err, "identity")
	var count int64
	require.NoError(t, model.DB.Model(&model.SupplierCharge{}).Where("channel_id=?", channel).Count(&count).Error)
	require.EqualValues(t, 2, count)
	require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: channel, Type: model.LogTypeConsume, RequestId: "ob-1", UpstreamRequestId: "dddai-101", PromptTokens: 9, CompletionTokens: 1, Other: `{"admin_info":{"chat_response_usage":{"usage_present":true,"prompt_tokens":9,"completion_tokens":1}}}`}).Error)
	reasons := map[string]int64{}
	n, err := countSupplierReviews(ctx, channel, key, 1, 300, reasons)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	require.Equal(t, map[string]int64{"missing_ob_key": 1, "usage_mismatch": 1, "missing_ob_request": 1}, reasons)
	line, err := ReconcileSupplierCharges(channel, key, supplierRequestLineID("dddai-101"))
	require.NoError(t, err)
	require.Len(t, line, 1)
	require.Equal(t, "key_unconfirmed", line[0].Match)
	require.Equal(t, "mismatch", line[0].UsageCheck)
	require.Nil(t, line[0].OBQuota)
	require.NotNil(t, line[0].ResponseUsage)
	require.EqualValues(t, 9, *line[0].ResponseUsage.Prompt)
}
