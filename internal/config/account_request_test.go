package config

import "testing"

func TestAccountRequestModesAndReceipt(t *testing.T) {
	base := `{"admin_url":"https://admin.example.test/api/v1","admin_api_key":"key","account_ids":[7]}`
	cases := []struct {
		raw  string
		want bool
	}{
		{`{"account_request":{"account_id":7,"prompt":"hello","token":"t1"}}`, true},
		{`{"account_request":{"account_id":8,"prompt":"hello","token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"prompt":"","token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"prompt":"hello","token":""}}`, false},
		{`{"account_request":{"account_id":7,"prompt":"hello","samples":1,"token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"mode":"other","prompt":"hello","token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"mode":"dubias","samples":1,"token":"t1"}}`, true},
		{`{"account_request":{"account_id":7,"mode":"dubias","samples":3,"model":"test-model","token":"t1"}}`, true},
		{`{"account_request":{"account_id":7,"mode":"dubias","token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"mode":"dubias","samples":2,"token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"mode":"dubias","samples":1,"prompt":"hello","token":"t1"}}`, false},
		{`{"account_request":{"account_id":8,"mode":"dubias","samples":1,"token":"t1"}}`, false},
		{`{"account_request":{"account_id":7,"mode":"dubias","samples":1}}`, false},
		{`{"account_request":{"mode":"dubias","token":"receipt"}}`, false},
		{`{"account_request":{"samples":1,"token":"receipt"}}`, false},
		{`{"account_request":{"token":"receipt"}}`, true},
		{`{"account_request":{}}`, true},
	}
	for _, tc := range cases {
		raw := base[:len(base)-1] + "," + tc.raw[1:]
		c, err := Decode([]byte(raw))
		if (err == nil) != tc.want {
			t.Fatalf("request %s accepted=%v, want %v", tc.raw, err == nil, tc.want)
		}
		if err == nil && c.AccountRequest.IsCommand() != (c.AccountRequest.AccountID > 0) {
			t.Fatalf("incorrect command or receipt classification for %s", tc.raw)
		}
	}
}
