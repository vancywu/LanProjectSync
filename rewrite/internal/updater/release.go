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

const giteeReleaseAPI = "https://gitee.com/api/v5/repos/vancywu/lan-project-sync/releases/latest"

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

func discoverRelease(ctx context.Context, hc *http.Client, manifestName, assetName string) ([]byte, string, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	request := func(endpoint string, limit int64, out any) error {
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
	var release releaseRecord
	if err := request(giteeReleaseAPI, 2<<20, &release); err != nil {
		return nil, "", err
	}
	if release.ID <= 0 {
		return nil, "", errors.New("版本服务缺少发布编号")
	}
	endpoint := strings.TrimSuffix(giteeReleaseAPI, "/latest") + fmt.Sprintf("/%d/attach_files", release.ID)
	var assets []releaseAttachment
	if err := request(endpoint, 2<<20, &assets); err != nil {
		return nil, "", err
	}
	var manifestURL, assetURL string
	for _, asset := range assets {
		link := asset.BrowserDownloadURL
		if link == "" {
			link = asset.DownloadURL
		}
		parsed, err := url.Parse(link)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			continue
		}
		switch asset.Name {
		case manifestName:
			manifestURL = link
		case assetName:
			assetURL = link
		}
	}
	if manifestURL == "" || assetURL == "" {
		return nil, "", errors.New("正式版本缺少更新清单或文件")
	}
	var envelope json.RawMessage
	if err := request(manifestURL, MaxManifest, &envelope); err != nil {
		return nil, "", err
	}
	if len(envelope) == 0 || string(envelope) == "null" {
		return nil, "", errors.New("更新清单为空")
	}
	return envelope, assetURL, nil
}
