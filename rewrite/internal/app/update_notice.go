package app

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type UpdateNoticeView struct {
	Message string `json:"message"`
	Time    int64  `json:"time"`
}

func (a *App) loadUpdateNotice() {
	path := filepath.Join(a.data, "update-result.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Time    int64  `json:"time"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Status != "failed" {
		_ = os.Remove(path)
		return
	}
	if result.Message == "" {
		result.Message = "更新未完成，已恢复原版本"
	}
	a.updateNotice = &UpdateNoticeView{Message: result.Message, Time: result.Time}
}
