package ayakaleaf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (m *Manager) CheckUpdates(ctx context.Context) error {
	return m.launchNoRefresh(ctx, "正在查询 Ayakaleaf Pro 发布", func(ctx context.Context) error {
		r, err := m.latestRelease(ctx)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.view.LatestVersion = r.Version
		m.view.ReleaseURL = r.Release.HTMLURL
		m.view.ReleaseNotes = r.Release.Body
		m.view.PublishedAt = r.Release.PublishedAt.UTC().Format(time.RFC3339)
		m.view.LastChecked = time.Now().Unix()
		m.view.UpdateAvailable = isNewer(r.Version, m.view.CurrentVersion)
		m.mu.Unlock()
		m.addLog("已检查上游 Ayakaleaf Pro 发布：v" + r.Version)
		return nil
	})
}

func (m *Manager) Install(ctx context.Context) error {
	return m.launch(ctx, "正在初始化 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		port, lan := m.saved.Port, m.saved.LAN
		m.mu.Unlock()
		distro, err := ensureAppDistro(ctx, m.dataDir, func(stage string) {
			m.setOperation(stage, "独立 WSL、Docker 镜像和应用缓存将保存在安装目录")
		})
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.saved.Distro = distro
		m.view.Distro = distro
		m.view.DistroInstalled = true
		m.view.DockerInstalled = true
		m.view.EnvironmentReady = true
		m.view.DockerReady = true
		m.mu.Unlock()
		_ = m.save()
		release, err := m.latestRelease(ctx)
		if err != nil {
			return fmt.Errorf("无法确认上游最新版本：%w", err)
		}
		m.setOperation("正在下载官方 Toolkit", "下载部署脚本")
		out, err := m.runWSLTimeout(ctx, distro, installScript(release.Version, port, lan), 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("正在下载服务镜像并启动", "下载服务器、数据库和 Git Bridge 镜像；TeX Live 编译镜像可在服务启动后按需下载")
		out, err = m.runStartScript(ctx, distro, 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("等待服务就绪", "正在等待 Ayakaleaf Pro Web 服务响应")
		if err = m.waitForReady(ctx, port, 15*time.Minute); err != nil {
			return fmt.Errorf("容器已启动，但 Web 服务尚未就绪：%w", err)
		}
		m.addLog("Ayakaleaf Pro v" + release.Version + " 已启动")
		return nil
	})
}

func (m *Manager) StartService(ctx context.Context) error {
	return m.launch(ctx, "正在启动 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		installed, distro, port := m.view.Installed, m.view.Distro, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runStartScript(ctx, distro, 45*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		return m.waitForReady(ctx, port, 10*time.Minute)
	})
}

func (m *Manager) runStartScript(ctx context.Context, distro string, timeout time.Duration) (string, error) {
	if err := m.ensureDistroKeepAlive(ctx, distro); err != nil {
		return "", err
	}
	return m.runWSLTimeout(ctx, distro, startScript(), timeout)
}

func (m *Manager) ensureDistroKeepAlive(ctx context.Context, distro string) error {
	if !strings.EqualFold(distro, appDistroName) {
		return errors.New("Ayakaleaf 保持进程仅允许用于 GeneralStore-Ayakaleaf")
	}
	m.keepAliveMu.Lock()
	defer m.keepAliveMu.Unlock()
	if m.keepAlive != nil {
		select {
		case <-m.keepAlive.done:
			m.keepAlive = nil
		default:
			return nil
		}
	}
	keepAlive, err := startDistroKeepAlive(ctx, distro)
	if err != nil {
		return err
	}
	m.keepAlive = keepAlive
	return nil
}

func (m *Manager) stopOwnedDistroRuntime(ctx context.Context, distro string) error {
	if !strings.EqualFold(distro, appDistroName) {
		return errors.New("Ayakaleaf 停止操作仅允许用于 GeneralStore-Ayakaleaf")
	}
	if err := terminateDistroRuntime(ctx, distro); err != nil {
		return err
	}
	m.clearDistroKeepAlive()
	return nil
}

func (m *Manager) hasActiveKeepAlive() bool {
	m.keepAliveMu.Lock()
	defer m.keepAliveMu.Unlock()
	if m.keepAlive == nil {
		return false
	}
	select {
	case <-m.keepAlive.done:
		m.keepAlive = nil
		return false
	default:
		return true
	}
}

func (m *Manager) clearDistroKeepAlive() {
	m.keepAliveMu.Lock()
	keepAlive := m.keepAlive
	m.keepAlive = nil
	m.keepAliveMu.Unlock()
	if keepAlive != nil && keepAlive.kill != nil {
		keepAlive.kill()
	}
}

func (m *Manager) InstallDocker(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在安装独立 Docker", "只在 GeneralStore-Ayakaleaf 中安装 Docker Engine 和 Compose", func(ctx context.Context) error {
		present, err := appDistroPresent(ctx, m.dataDir)
		if err != nil {
			return err
		}
		if !present {
			return errors.New("没有找到经过校验的 GeneralStore-Ayakaleaf 环境")
		}
		workCtx, cancel := context.WithTimeout(ctx, 45*time.Minute)
		defer cancel()
		if err := provisionDocker(workCtx, appDistroName); err != nil {
			return err
		}
		m.addLog("已在 GeneralStore-Ayakaleaf 中安装 Docker Engine 和 Compose")
		return nil
	})
}

func (m *Manager) UninstallDocker(ctx context.Context) error {
	return m.launchWithDetail(ctx, "正在卸载独立 Docker", "只移除 GeneralStore-Ayakaleaf 内的 Docker、容器和镜像；Ayakaleaf 项目、配置与备份保留", func(ctx context.Context) error {
		present, err := appDistroPresent(ctx, m.dataDir)
		if err != nil {
			return err
		}
		if !present {
			return errors.New("没有找到经过校验的 GeneralStore-Ayakaleaf 环境")
		}
		out, err := m.runWSLTimeout(ctx, appDistroName, uninstallDockerScript(), 20*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, appDistroName)
		}
		return err
	})
}

func (m *Manager) UninstallWSL(ctx context.Context) error {
	return m.uninstallOwnedWSL(ctx, false)
}

func (m *Manager) UninstallComplete(ctx context.Context) error {
	return m.uninstallOwnedWSL(ctx, true)
}

func (m *Manager) uninstallOwnedWSL(ctx context.Context, removeManagerData bool) error {
	operation := "正在卸载 Ayakaleaf 独立 WSL"
	detail := "仅注销并删除 GeneralStore-Ayakaleaf，不更改 Windows WSL 功能或其他发行版"
	if removeManagerData {
		operation = "正在完全卸载 Ayakaleaf Pro"
		detail = "先保留论文项目数据，再注销面板专属 Ubuntu 并清理 Docker、镜像、缓存和面板管理文件"
	}
	return m.launchWithDetail(ctx, operation, detail, func(ctx context.Context) error {
		preservedProjects := ""
		if removeManagerData {
			var err error
			preservedProjects, err = m.exportAyakaleafProjects(ctx)
			if err != nil {
				return fmt.Errorf("论文项目数据导出失败，尚未继续卸载：%w", err)
			}
		}
		// Stop the keep-alive handle before unregistering, otherwise WSL may keep
		// the distro busy and leave its virtual disk behind.
		m.clearDistroKeepAlive()
		if err := uninstallOwnedDistro(ctx, m.dataDir, removeManagerData); err != nil {
			return err
		}
		if preservedProjects != "" {
			m.addLog("论文项目数据已导出并保留：" + preservedProjects)
		} else if removeManagerData {
			m.addLog("没有发现可保留的论文项目数据")
		}
		if removeManagerData {
			m.addLog("已注销 GeneralStore-Ayakaleaf，并清理 Ayakaleaf 管理目录")
		} else {
			m.addLog("已移除 GeneralStore-Ayakaleaf 独立环境")
		}
		return nil
	})
}

func (m *Manager) StopService(ctx context.Context) error {
	return m.launch(ctx, "正在停止 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		installed, distro := m.view.Installed, m.view.Distro
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		out, err := m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err == nil {
			err = m.stopOwnedDistroRuntime(ctx, distro)
		}
		return err
	})
}

func (m *Manager) SetLAN(ctx context.Context, enabled bool) error {
	return m.launchWithDetail(ctx, "正在应用局域网访问设置", "", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed, wasRunning, port := m.view.Distro, m.view.Installed, m.view.Running, m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("请先安装 Ayakaleaf Pro")
		}
		listen := "127.0.0.1"
		if enabled {
			listen = "0.0.0.0"
		}
		out, err := m.runWSLTimeout(ctx, distro, setLANScript(listen), 2*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		if !wasRunning {
			m.addLog("局域网访问设置已保存；服务启动时生效")
			return nil
		}
		out, err = m.runStartScript(ctx, distro, 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		if err = m.waitForReady(ctx, port, 10*time.Minute); err != nil {
			return fmt.Errorf("网络访问设置已保存，但服务重启后尚未就绪：%w", err)
		}
		if enabled {
			m.addLog(fmt.Sprintf("已启用局域网监听，端口 %d；若其他设备连接失败，请允许 Windows 防火墙的此 TCP 端口", port))
		}
		return nil
	})
}

func (m *Manager) Update(ctx context.Context) error {
	return m.launch(ctx, "正在更新 Ayakaleaf Pro", func(ctx context.Context) error {
		m.mu.Lock()
		distro, installed := m.view.Distro, m.view.Installed
		current := m.view.CurrentVersion
		latest := m.view.LatestVersion
		port := m.saved.Port
		m.mu.Unlock()
		if !installed {
			return errors.New("尚未安装 Ayakaleaf Pro")
		}
		r, err := m.latestRelease(ctx)
		if err != nil {
			return err
		}
		latest = r.Version
		m.mu.Lock()
		m.view.LatestVersion = latest
		m.view.ReleaseURL = r.Release.HTMLURL
		m.view.ReleaseNotes = r.Release.Body
		m.view.PublishedAt = r.Release.PublishedAt.UTC().Format(time.RFC3339)
		m.view.LastChecked = time.Now().Unix()
		m.view.UpdateAvailable = isNewer(latest, current)
		m.mu.Unlock()
		if !versionPattern.MatchString(latest) {
			return errors.New("上游返回的版本号格式无效")
		}
		if !versionPattern.MatchString(current) {
			return errors.New("已安装版本号无效，无法安全执行升级")
		}
		if !isNewer(latest, current) {
			return errors.New("当前已经是上游最新版本")
		}
		m.setOperation("正在下载 Ayakaleaf Pro 镜像", "服务保持运行，先准备更新镜像")
		out, err := m.runWSLTimeout(ctx, distro, pullScript(latest), 90*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		m.setOperation("正在停止服务并备份数据", "项目文件、MongoDB、Redis、设置和密钥配置都会写入备份")
		out, err = m.runWSLTimeout(ctx, distro, stopScript(), 3*time.Minute)
		m.captureOutput(out)
		if err != nil {
			return err
		}
		backupID := backupID("preupdate")
		out, err = m.runWSLTimeout(ctx, distro, backupStoppedScript(backupID), 30*time.Minute)
		m.captureOutput(out)
		if err != nil {
			restartOut, restartErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
			m.captureOutput(restartOut)
			if restartErr != nil {
				return fmt.Errorf("更新前备份失败，原服务也未能重新启动：备份错误：%v；启动错误：%w", err, restartErr)
			}
			return fmt.Errorf("更新前备份失败，已尝试重新启动原服务：%w", err)
		}
		m.setOperation("正在切换 Ayakaleaf Pro 版本", "保留部署 Toolkit 版本不变")
		out, err = m.runWSLTimeout(ctx, distro, setVersionScript(latest), 2*time.Minute)
		m.captureOutput(out)
		if err == nil {
			out, err = m.runStartScript(ctx, distro, 45*time.Minute)
			m.captureOutput(out)
		}
		if err == nil {
			err = m.waitForReady(ctx, port, 15*time.Minute)
		}
		if err != nil {
			m.setOperation("正在恢复旧镜像版本", "已保留更新前备份；若新版已执行数据库迁移，恢复备份可回到更新前数据")
			_, revertErr := m.runWSLTimeout(context.Background(), distro, setVersionScript(current), 2*time.Minute)
			startOut, startErr := m.runStartScript(context.Background(), distro, 45*time.Minute)
			m.captureOutput(startOut)
			if revertErr == nil && startErr == nil {
				startErr = m.waitForReady(context.Background(), port, 10*time.Minute)
			}
			if revertErr != nil || startErr != nil {
				return fmt.Errorf("更新后服务未就绪；备份 %s 已保留，旧版本自动恢复未完成（恢复错误：%v；启动错误：%v）：%w", backupID, revertErr, startErr, err)
			}
			return fmt.Errorf("新版服务未就绪，已切回 v%s；更新前备份为 %s，若数据库迁移已执行请从该备份恢复：%w", current, backupID, err)
		}
		m.addLog(fmt.Sprintf("Ayakaleaf Pro 已更新：v%s → v%s；备份 %s", current, latest, backupID))
		return nil
	})
}
