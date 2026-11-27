package ayakaleaf

import (
	"context"
	"errors"
	"fmt"
	"time"
)

func (m *Manager) CreateBackup(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在创建 Ayakaleaf Pro 备份", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed, port := m.view.Distro, m.view.Installed, m.saved.Port
		wasRunning := m.view.Running
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		if wasRunning {
			m.setOperation("正在停止服务", "为创建一致性备份，数据库服务会短暂停止")
		}
		sout, stopErr := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(sout)
		if stopErr != nil {
			return stopErr
		}
		id := backupID("manual")
		out, err := m.runWSLTimeout(ctx, distro, backupStoppedScript(id), 30*time.Minute)
		m.captureOutput(out)
		if wasRunning {
			startOut, startErr := m.runStartScript(context.Background(), distro, 30*time.Minute)
			m.captureOutput(startOut)
			if startErr == nil {
				startErr = m.waitForReady(ctx, port, 10*time.Minute)
			}
			if err != nil && startErr != nil {
				return fmt.Errorf("创建备份和重新启动服务均失败：备份错误：%v；启动错误：%w", err, startErr)
			}
			if err == nil {
				err = startErr
			}
		} else {
			_ = m.stopOwnedDistroRuntime(context.Background(), distro)
		}
		if err == nil {
			m.addLog("已创建备份 " + id)
		}
		return err
	})
}

func (m *Manager) Restore(ctx context.Context, id string) error {
	if !backupPattern.MatchString(id) {
		return errors.New("备份编号无效")
	}
	return m.launchWithDetail(ctx, "正在恢复 Ayakaleaf Pro 备份", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed, wasRunning, port := m.view.Distro, m.view.Installed, m.view.Running, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		beforeID := backupID("before-restore")
		out, err = m.runWSLTimeout(ctx, distro, backupStoppedScript(beforeID), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			if wasRunning {
				restartOut, restartErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
				m.captureOutput(restartOut)
				if restartErr == nil {
					restartErr = m.waitForReady(context.Background(), port, 10*time.Minute)
				}
				if restartErr != nil {
					return fmt.Errorf("恢复前安全备份失败，原服务也未能重新启动：备份错误：%v；启动错误：%w", err, restartErr)
				}
				return fmt.Errorf("恢复前安全备份失败，已尝试重新启动原服务：%w", err)
			}
			_ = m.stopOwnedDistroRuntime(context.Background(), distro)
			return fmt.Errorf("恢复前安全备份失败，服务仍保持停止：%w", err)
		}
		out, err = m.runWSLTimeout(ctx, distro, restoreScript(id), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			_, rollbackErr := m.runWSLTimeout(context.Background(), distro, restoreScript(beforeID), 30*time.Minute)
			if rollbackErr == nil && wasRunning {
				_, rollbackErr = m.runStartScript(context.Background(), distro, 45*time.Minute)
				if rollbackErr == nil {
					rollbackErr = m.waitForReady(context.Background(), port, 10*time.Minute)
				}
			} else if !wasRunning {
				_ = m.stopOwnedDistroRuntime(context.Background(), distro)
			}
			if rollbackErr != nil {
				return fmt.Errorf("恢复失败，且回到原状态未完成；安全备份 %s 已保留：%w", beforeID, err)
			}
			return fmt.Errorf("恢复失败，已回到原状态；安全备份 %s 仍保留：%w", beforeID, err)
		}
		if wasRunning {
			out, err = m.runStartScript(ctx, distro, 45*time.Minute)
			m.captureOutput(out)
			if err != nil {
				return fmt.Errorf("数据已还原，但服务启动失败；恢复前备份 %s 已保留：%w", beforeID, err)
			}
			if err = m.waitForReady(ctx, port, 15*time.Minute); err != nil {
				return fmt.Errorf("数据已还原，但 Web 服务尚未就绪；恢复前备份 %s 已保留：%w", beforeID, err)
			}
		} else {
			_ = m.stopOwnedDistroRuntime(context.Background(), distro)
		}
		m.addLog(fmt.Sprintf("已恢复备份 %s；恢复前状态备份为 %s", id, beforeID))
		return nil
	})
}

func (m *Manager) CleanCache(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清理 Ayakaleaf 构建缓存", "只清理 GeneralStore 独立运行环境中的构建缓存", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro 环境")
		}
		out, err := m.runWSLTimeout(ctx, distro, cleanCacheScript(), 10*time.Minute)
		m.captureOutput(out)
		return err
	})
}

func (m *Manager) ClearDependencies(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清空 Ayakaleaf Toolkit 依赖", "停止 Ayakaleaf 容器；保留项目数据、配置和备份", func(ctx context.Context) error {
		m.mu.Lock()
		distro, toolkitReady := m.view.Distro, m.view.ToolkitReady
		m.mu.Unlock()
		if !toolkitReady {
			return errors.New("未发现可清理的 Ayakaleaf Toolkit")
		}
		out, err := m.runWSLTimeout(ctx, distro, clearDependenciesScript(), 10*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) ClearImages(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在清空 Ayakaleaf 镜像", "停止 Ayakaleaf 容器后移除 Ayakaleaf Pro、Git Bridge 和 TeX Live 镜像；保留 MongoDB、Redis 镜像与数据卷", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro 环境")
		}
		out, err := m.runWSLTimeout(ctx, distro, clearImagesScript(), 20*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) PullCompileImages(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在下载 TeX Live 编译镜像", "启动论文服务并下载 Toolkit 配置的 TeX Live 镜像；首次下载可能较大", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("请先初始化 Ayakaleaf Pro")
		}
		if err := m.ensureDistroKeepAlive(ctx, distro); err != nil {
			return err
		}
		out, err := m.runWSLTimeout(ctx, distro, pullCompileImagesScript(), 90*time.Minute)
		m.captureOutput(out)
		return err
	})
}

func (m *Manager) LoadLogs(ctx context.Context) error {
	return m.launchNoRefresh(ctx, "正在读取 Ayakaleaf Pro 日志", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		wasRunning, _ := distroRunning(ctx, distro)
		out, err := m.runWSLTimeout(ctx, distro, logsScript(), 2*time.Minute)
		m.mu.Lock()
		m.view.Logs = tailLines(out, 200)
		m.mu.Unlock()
		if !wasRunning && !m.hasActiveKeepAlive() {
			_ = terminateDistroRuntime(context.Background(), distro)
		}
		m.signal()
		return err
	})
}
