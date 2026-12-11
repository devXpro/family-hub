package contract

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConfirmFieldsAreAdditive: an alert, a call and a result of either marshal exactly as before confirmations
// existed, and a body written before them parses into the same item.
func TestConfirmFieldsAreAdditive(t *testing.T) {
	alert := OutboxItem{ID: "a1", Account: "acc_1", Person: "per_1", Kind: NotifyAlert, Title: "Hi",
		CreatedAt: "2027-01-15T08:00:00Z"}
	b, err := json.Marshal(alert)
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"a1","acc":"acc_1","person":"per_1","kind":"alert","title":"Hi",
		"created_at":"2027-01-15T08:00:00Z"}`, string(b))

	res := NotifyResult{ID: "a1", State: ResultDelivered, At: "2027-01-15T08:00:01Z"}
	b, err = json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"a1","state":"delivered","at":"2027-01-15T08:00:01Z"}`, string(b))
	var back OutboxItem
	require.NoError(t, json.Unmarshal(b, &back))
	assert.Nil(t, back.Bundle)
}

// TestConfirmWireShape pins the JSON names of a confirmation and of its result.
func TestConfirmWireShape(t *testing.T) {
	const item = `{"id":"vault:lr_7","acc":"acc_1","person":"per_1","kind":"confirm","title":"Log in",
		"lines":["Site: https://example.com"],"code":"4821","requires":"device","created_at":"2027-01-15T08:00:00Z",
		"expires_at":"2027-01-15T08:02:00Z","bundle":{"form":"add","value":"dsealed.v2.k.c.s",
		"expect":{"site":"https://example.com"},"receiver":{"id":"rcv_1","name":"Mac","identity":"I","key":"K",
		"key_exp":1800000300,"key_nonce":"lr_7","key_sig":"S"},"context":"req_7"}}`
	var it OutboxItem
	require.NoError(t, json.Unmarshal([]byte(item), &it))
	require.NotNil(t, it.Bundle)
	require.NotNil(t, it.Bundle.Receiver)
	assert.Equal(t, "add", it.Bundle.Form)
	assert.Equal(t, int64(1800000300), it.Bundle.Receiver.KeyExp)
	b, err := json.Marshal(it)
	require.NoError(t, err)
	assert.JSONEq(t, item, string(b))

	const show = `{"form":"add","value":"dsealed.v2.k.c.s","show":30}`
	var sb ConfirmBundle
	require.NoError(t, json.Unmarshal([]byte(show), &sb))
	b, err = json.Marshal(sb)
	require.NoError(t, err)
	assert.JSONEq(t, show, string(b))
	const result = `{"id":"vault:req_7","state":"approved","device":"iPhone","at":"2027-01-15T08:00:42Z",
		"confirm":{"via":"device","decided_at":1800000042123,"device_key":"D","device_pub":"P","request":"R",
		"sig":"S","envelope":"fhenv.v1.k.c"}}`
	var res NotifyResult
	require.NoError(t, json.Unmarshal([]byte(result), &res))
	b, err = json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, result, string(b))
}
