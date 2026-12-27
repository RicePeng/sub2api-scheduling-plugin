package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/monitor"
)

func TestFingerprintRetiresDuringModelLookup(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/admin/accounts/7":
			fmt.Fprint(w, `{"code":0,"data":{"id":7,"type":"apikey","platform":"openai","extra":{"openai_responses_supported":false}}}`)
		case "/api/v1/admin/accounts/7/models":
			close(started)
			<-r.Context().Done()
			close(canceled)
		case "/api/v1/admin/accounts/7/test":
			t.Error("retired request reached a billable endpoint")
		default:
			http.NotFound(w, r)
		}
	}))
	defer admin.Close()
	s := New("test", "fixture")
	defer s.Close()
	ctx := t.Context()
	apply := func(raw []byte) {
		t.Helper()
		result, err := s.ApplyConfig(ctx, &pluginv1.ApplyConfigRequest{ConfigJson: raw})
		if err != nil || !result.GetApplied() {
			t.Fatalf("apply failed: %v %s", err, result.GetMessage())
		}
	}
	c := config.Defaults()
	c.AdminURL, c.AdminAPIKey, c.AccountIDs = admin.URL+"/api/v1", "fixture-key", []int64{7}
	apply(c.JSON())
	c.AccountRequest = config.AccountRequest{Token: "retire", AccountID: 7, Mode: config.RequestModeDubias, Samples: 3}
	v, err := s.ValidateConfig(ctx, &pluginv1.ValidateConfigRequest{ConfigJson: c.JSON()})
	if err != nil || !v.GetValid() {
		t.Fatalf("validation failed: %v %s", err, v.GetMessage())
	}
	apply(v.NormalizedConfigJson)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("model lookup did not start")
	}
	// A new connection can reuse the same numeric account ID.
	c.AccountRequest = config.AccountRequest{}
	c.AdminURL = admin.URL + "/other/api/v1"
	apply(c.JSON())
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("changing the connection left the old model lookup active")
	}
	h, err := s.Health(ctx, &pluginv1.HealthRequest{})
	var status monitor.Status
	if err != nil || json.Unmarshal([]byte(h.GetStatusJson()), &status) != nil || status.AccountRequest != nil {
		t.Fatal("retired request leaked into the new connection's health status")
	}
}
