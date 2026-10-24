package main

import (
	"errors"
	"fmt"

	"lanprojectsync/internal/updater"
)

func (a *App) UpdateManifest(product string) ([]byte, bool) {
	switch product {
	case updater.ProductID:
		return a.updates.UpdateManifest(product)
	case updater.FrontendProductID:
		return a.frontendUpdates.UpdateManifest(product)
	default:
		return nil, false
	}
}

func (a *App) ReadUpdateChunk(product, digest string, index int) ([]byte, error) {
	switch product {
	case updater.ProductID:
		return a.updates.ReadUpdateChunk(product, digest, index)
	case updater.FrontendProductID:
		return a.frontendUpdates.ReadUpdateChunk(product, digest, index)
	default:
		return nil, errors.New("该更新产品不存在")
	}
}

func (a *App) applyFrontendUpdate() error {
	archivePath, verified, err := a.frontendUpdates.ReadyArtifact()
	if err != nil {
		return err
	}
	if verified.Manifest.Product != updater.FrontendProductID || verified.Manifest.Asset != updater.FrontendAssetName {
		return errors.New("更新包类型无效")
	}
	archivePath, err = persistFrontendArchive(archivePath, a.data, verified.Digest, verified.Manifest.SHA256)
	if err != nil {
		return fmt.Errorf("无法保存界面资源：%w", err)
	}
	root, err := unpackFrontendArchive(archivePath, a.data, verified.Digest)
	if err != nil {
		return fmt.Errorf("无法应用界面更新：%w", err)
	}
	if err := saveFrontendActivation(a.data, verified); err != nil {
		return fmt.Errorf("无法保存界面版本：%w", err)
	}
	if err := a.frontendAssets.SetRoot(root); err != nil {
		return err
	}
	a.frontendUpdates.MarkInstalled()
	a.mu.Lock()
	a.frontendVersion = verified.Manifest.Version
	a.frontendSequence = fmt.Sprint(verified.Manifest.Sequence)
	a.frontendReload = true
	a.mu.Unlock()
	a.changed()
	return nil
}
