package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const giteeRepoURL = "https://gitee.com/vancywu/lan-project-sync"

// Gitee's public API is aggressively rate-limited for anonymous clients and
// frequently answers 403 from shared LAN/NAT addresses. Keep the API as the
// primary source, but fall back to the public release page JSON that Gitee
// serves when the API is unavailable.
var giteeReleaseAPI = giteeRepoURL + "/api/v5/repos/vancywu/lan-project-sync/releases/latest"
var giteeReleasePage = giteeRepoURL + "/releases/latest"

var ErrNoRelease = errors.New("远程仓库尚无正式版本")

type releaseRecord struct {
	ID      int64  `json:"id"`
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
}

type releaseAttachment struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	DownloadURL        string `json:"download_url"`
	Size               int64  `json:"size"`
}

type releasePage struct {
	Release struct {
		Tag struct {
			Name string `json:"name"`
		} `json:"tag"`
		Release struct {
			AttachFiles []releasePageAttachment `json:"attach_files"`
		} `json:"release"`
	} `json:"release"`
}

type releasePageAttachment struct {
	Name           string `json:"name"`
	DownloadURL    string `json:"download_url"`
	CLIDownloadURL string `json:"cli_download_url"`
	CensorFailed   bool   `json:"censor_failed"`
}

func discoverRelease(ctx context.Context, hc *http.Client, manifestName, assetName string) ([]byte, string, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	envelope, assetURL, apiErr := discoverReleaseAPI(ctx, hc, manifestName, assetName)
	if apiErr == nil {
		return envelope, assetURL, nil
	}
	envelope, assetURL, pageErr := discoverReleasePage(ctx, hc, manifestName, assetName)
	if pageErr == nil {
		return envelope, assetURL, nil
	}
	if apiErr == ErrNoRelease && pageErr == ErrNoRelease {
		return nil, "", ErrNoRelease
	}
	return nil, "", fmt.Errorf("Gitee 版本服务不可用（接口：%v；发布页：%v）", apiErr, pageErr)
}

func discoverReleaseAPI(ctx context.Context, hc *http.Client, manifestName, assetName string) ([]byte, string, error) {
	var release releaseRecord
	if err := requestJSON(ctx, hc, giteeReleaseAPI, 2<<20, &release); err != nil {
		return nil, "", err
	}
	if release.ID <= 0 {
		return nil, "", errors.New("版本服务缺少发布编号")
	}
	endpoint := strings.TrimSuffix(giteeReleaseAPI, "/latest") + fmt.Sprintf("/%d/attach_files", release.ID)
	var assets []releaseAttachment
	if err := requestJSON(ctx, hc, endpoint, 2<<20, &assets); err != nil {
		return nil, "", err
	}
	var manifestURL, assetURL string
	for _, asset := range assets {
		link := asset.BrowserDownloadURL
		if link == "" {
			link = asset.DownloadURL
		}
		if !validReleaseURL(link) {
			continue
		}
		switch asset.Name {
		case manifestName:
			manifestURL = link
		case assetName:
			assetURL = link
		}
	}
	return fetchReleaseManifest(ctx, hc, manifestURL, assetURL)
}

func discoverReleasePage(ctx context.Context, hc *http.Client, manifestName, assetName string) ([]byte, string, error) {
	var page releasePage
	if err := requestJSON(ctx, hc, giteeReleasePage, 2<<20, &page); err != nil {
		return nil, "", err
	}
	var manifestURL, assetURL string
	for _, asset := range page.Release.Release.AttachFiles {
		if asset.CensorFailed {
			continue
		}
		link := strings.TrimSpace(asset.CLIDownloadURL)
		if link == "" {
			link = strings.TrimSpace(asset.DownloadURL)
		}
		if strings.HasPrefix(link, "/") {
			if base, err := url.Parse(giteeRepoURL); err == nil && base.Scheme != "" && base.Host != "" {
				link = base.Scheme + "://" + base.Host + link
			}
		}
		if !validReleaseURL(link) {
			continue
		}
		switch asset.Name {
		case manifestName:
			manifestURL = link
		case assetName:
			assetURL = link
		}
	}
	return fetchReleaseManifest(ctx, hc, manifestURL, assetURL)
}

func fetchReleaseManifest(ctx context.Context, hc *http.Client, manifestURL, assetURL string) ([]byte, string, error) {
	if manifestURL == "" || assetURL == "" {
		return nil, "", errors.New("正式版本缺少更新清单或文件")
	}
	var envelope json.RawMessage
	if err := requestJSON(ctx, hc, manifestURL, MaxManifest, &envelope); err != nil {
		return nil, "", err
	}
	if len(envelope) == 0 || string(envelope) == "null" {
		return nil, "", errors.New("更新清单为空")
	}
	return envelope, assetURL, nil
}

func validReleaseURL(link string) bool {
	parsed, err := url.Parse(strings.TrimSpace(link))
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}

func requestJSON(ctx context.Context, hc *http.Client, endpoint string, limit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LanProjectSync-Updater")
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNoRelease
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("版本服务返回 HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return errors.New("版本信息超过大小限制")
	}
	return json.Unmarshal(body, out)
}
