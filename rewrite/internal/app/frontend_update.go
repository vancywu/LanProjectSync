package app

import (
	"errors"

	"lanprojectsync/internal/updater"
)

// UpdateManifest 与 ReadUpdateChunk 只服务唯一的软件更新产品；对端按产品名向本机索取更新包。
func (a *App) UpdateManifest(product string) ([]byte, bool) {
	if product != updater.ProductID {
		return nil, false
	}
	return a.updates.UpdateManifest(product)
}

func (a *App) ReadUpdateChunk(product, digest string, index int) ([]byte, error) {
	if product != updater.ProductID {
		return nil, errors.New("该更新产品不存在")
	}
	return a.updates.ReadUpdateChunk(product, digest, index)
}
