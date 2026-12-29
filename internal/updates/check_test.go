package updates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCheckOfficialRelease(t *testing.T) {
	const download = "https://github.com/RicePeng/sub2api-scheduling-plugin/releases/download/v0.1.8/sub2api-scheduling-plugin-0.1.8.s2plugin"
	const body = `{"tag_name":"v0.1.8","draft":false,"prerelease":false,
		"body":" 更新说明 ","published_at":"2026-12-28T01:23:45Z","html_url":"https://unrelated.invalid/",
		"assets":[{"name":"other.zip","state":"uploaded"},
		{"name":"sub2api-scheduling-plugin-0.1.8.s2plugin","state":"uploaded","browser_download_url":"` + download + `"}]}`
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != "https://api.github.com/repos/RicePeng/sub2api-scheduling-plugin/releases/latest" ||
			r.Body != nil || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("expected an anonymous, metadata-only GitHub request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, tc := range []struct {
		current string
		newer   bool
	}{
		{"0.1.7", true}, {"v0.1.8-dev", true}, {"0.1.8-Beta3+local", true},
		{"0.1.8", false}, {"0.1.8+build.1", false}, {"0.1.10-dev", false},
		{"0.2.0", false}, {"1.0.0", false}, {"0.0.99", true},
	} {
		got, err := check(t.Context(), tc.current, transport)
		if err != nil || got.Available != tc.newer || got.LatestVersion != "0.1.8" || got.DownloadURL != download ||
			got.ReleaseURL != releasesURL+"tag/v0.1.8" || got.PublishedAt != "2026-12-28T01:23:45Z" || got.Notes != "更新说明" {
			t.Errorf("%s: release = %+v, err = %v", tc.current, got, err)
		}
	}
}

func TestCheckWithoutVerifiedAsset(t *testing.T) {
	const name = "sub2api-scheduling-plugin-0.1.8.s2plugin"
	const url = releasesURL + "download/v0.1.8/" + name
	for _, assets := range []string{
		`[]`,
		`[{"name":"` + name + `","state":"uploaded","browser_download_url":"https://unrelated.invalid/installer"}]`,
		`[{"name":"` + name + `","state":"starter","browser_download_url":"` + url + `"}]`,
		`[{"name":"different.s2plugin","state":"uploaded","browser_download_url":"` + url + `"}]`,
	} {
		body := fmt.Sprintf(`{"tag_name":"v0.1.8","body":%q,"assets":%s}`, strings.Repeat("新", maxNotesRunes+1), assets)
		got, err := check(t.Context(), "0.1.7", roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}))
		if err != nil || !got.Available || got.DownloadURL != "" || got.ReleaseURL != releasesURL+"tag/v0.1.8" ||
			len([]rune(got.Notes)) != maxNotesRunes || !strings.HasSuffix(got.Notes, "…") {
			t.Errorf("unexpected fallback for %s: %v", assets, err)
		}
	}
}

func TestCheckRejectsInvalidReleasesAndNetworkFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{"draft", 200, `{"tag_name":"v1.0.0","draft":true}`, nil},
		{"prerelease", 200, `{"tag_name":"v1.0.0","prerelease":true}`, nil},
		{"beta tag", 200, `{"tag_name":"v1.0.0-Beta1"}`, nil},
		{"malformed tag", 200, `{"tag_name":"v1.00.0"}`, nil},
		{"invalid response", 200, "private-data", nil},
		{"body limit", 200, `{"tag_name":"v1.0.0"}` + strings.Repeat(" ", maxResponseSize), nil},
		{"redirect", 302, "", nil},
		{"restricted", 403, "private-data", nil},
		{"no release", 404, "", nil},
		{"rate limit", 429, "", nil},
		{"server failure", 502, "private-data", nil},
		{"network failure", 0, "", errors.New("private-data")},
		{"timeout", 0, "", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			_, err := check(t.Context(), "0.1.7", roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{
					StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)),
					Header: http.Header{"Location": {"https://unrelated.invalid/private-data"}},
				}, nil
			}))
			if err == nil || strings.Contains(err.Error(), "private-data") || calls != 1 {
				t.Fatalf("calls = %d, error = %v", calls, err)
			}
		})
	}
}
