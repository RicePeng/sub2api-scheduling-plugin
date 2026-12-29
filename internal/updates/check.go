// Package updates checks public releases without using the host's API client.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	repository      = "RicePeng/sub2api-scheduling-plugin"
	latestURL       = "https://api.github.com/repos/" + repository + "/releases/latest"
	releasesURL     = "https://github.com/" + repository + "/releases/"
	maxResponseSize = 1 << 20
	maxNotesRunes   = 4000
)

type Release struct {
	LatestVersion string `json:"latest_version"`
	Available     bool   `json:"available"`
	ReleaseURL    string `json:"release_url"`
	DownloadURL   string `json:"download_url,omitempty"`
	Notes         string `json:"notes,omitempty"`
	PublishedAt   string `json:"published_at,omitempty"`
}

type githubRelease struct {
	Tag         string `json:"tag_name"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name  string `json:"name"`
		State string `json:"state"`
		URL   string `json:"browser_download_url"`
	} `json:"assets"`
}

// Check reads release metadata only. Installation remains a host operation.
func Check(ctx context.Context, current string) (Release, error) {
	return check(ctx, current, http.DefaultTransport)
}

func check(ctx context.Context, current string, transport http.RoundTripper) (Release, error) {
	local := pluginVersion.FindStringSubmatch(current)
	if local == nil {
		return Release{}, errors.New("无法识别当前插件版本")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Release{}, errors.New("无法创建版本检查请求")
	}
	req.Header.Set("User-Agent", "Sub2API-Scheduling-Plugin")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Release{}, errors.New("检查更新超时，请稍后重试")
		}
		return Release{}, errors.New("无法连接 GitHub，请检查插件运行节点的网络")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return Release{}, errors.New("GitHub 暂时限制访问，请稍后重试")
	case http.StatusNotFound:
		return Release{}, errors.New("GitHub 上未找到正式发布版")
	default:
		return Release{}, fmt.Errorf("GitHub 版本查询失败（HTTP %d）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil || len(body) > maxResponseSize {
		return Release{}, errors.New("无法读取 GitHub 版本信息")
	}
	var remote githubRelease
	if json.Unmarshal(body, &remote) != nil || remote.Draft || remote.Prerelease {
		return Release{}, errors.New("GitHub 返回的正式版信息无效")
	}
	latest := stableTag.FindStringSubmatch(remote.Tag)
	if latest == nil {
		return Release{}, errors.New("无法识别 GitHub 正式版标签")
	}
	result := Release{
		LatestVersion: strings.TrimPrefix(remote.Tag, "v"),
		Available:     isNewer(latest, local),
		ReleaseURL:    releasesURL + "tag/" + remote.Tag,
		Notes:         strings.TrimSpace(remote.Body),
		PublishedAt:   remote.PublishedAt,
	}
	if notes := []rune(result.Notes); len(notes) > maxNotesRunes {
		result.Notes = string(notes[:maxNotesRunes-1]) + "…"
	}
	name := "sub2api-scheduling-plugin-" + result.LatestVersion + ".s2plugin"
	download := releasesURL + "download/" + remote.Tag + "/" + name
	for _, asset := range remote.Assets {
		if asset.State == "uploaded" && asset.Name == name && asset.URL == download {
			result.DownloadURL = download
			break
		}
	}
	return result, nil
}

const (
	coreVersion = `(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`
	identifiers = `[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*`
)

var (
	stableTag     = regexp.MustCompile(`^v` + coreVersion + `$`)
	pluginVersion = regexp.MustCompile(`^v?` + coreVersion + `(-` + identifiers + `)?(?:\+` + identifiers + `)?$`)
)

func isNewer(latest, local []string) bool {
	// Canonical decimal components compare by digit count, then lexically.
	for i := 1; i <= 3; i++ {
		if len(latest[i]) != len(local[i]) {
			return len(latest[i]) > len(local[i])
		}
		if latest[i] != local[i] {
			return latest[i] > local[i]
		}
	}
	// At the same core version a stable release supersedes any prerelease.
	return local[4] != ""
}
