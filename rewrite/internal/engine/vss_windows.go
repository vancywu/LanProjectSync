package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// VSSSnapshot describes a Windows Volume Shadow Copy holding one project.
// The snapshot is immutable: files created, appended or overwritten after its
// creation are not visible through Root.
type VSSSnapshot struct {
	ID      string  `json:"id"`
	Device  string  `json:"device"`
	Volume  string  `json:"volume"`
	Project string  `json:"project"`
	Root    string  `json:"root"`
	Created float64 `json:"created"`
}

type vssCreateResult struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Volume string `json:"volume"`
}

func VSSElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// CreateVSSSnapshot creates a client-accessible shadow copy of the volume that
// contains projectPath. The calling process must be elevated; the shadow copy
// itself is created without pausing the experiment.
func CreateVSSSnapshot(projectPath string) (*VSSSnapshot, error) {
	if !VSSElevated() {
		return nil, fmt.Errorf("一致性快照需要管理员权限，请以管理员身份运行本软件")
	}
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(abs)
	if volume == "" || strings.HasPrefix(abs, `\\`) {
		return nil, fmt.Errorf("一致性快照暂不支持网络路径")
	}
	volumeRoot := volume + `\`
	rel, err := filepath.Rel(volumeRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, `..\`) {
		return nil, fmt.Errorf("项目路径不在可快照卷内")
	}
	result, err := runVSSPowerShell(vssCreateScript(volumeRoot))
	if err != nil {
		return nil, err
	}
	first, last := strings.IndexByte(string(result), '{'), strings.LastIndexByte(string(result), '}')
	if first < 0 || last < first {
		return nil, fmt.Errorf("VSS 未返回有效结果")
	}
	var created vssCreateResult
	if err = json.Unmarshal(result[first:last+1], &created); err != nil || created.ID == "" || created.Device == "" {
		return nil, fmt.Errorf("无法解析 VSS 快照结果")
	}
	root := strings.TrimRight(created.Device, `\`)
	if rel != "." {
		root += `\` + rel
	}
	snapshot := &VSSSnapshot{ID: created.ID, Device: created.Device, Volume: created.Volume, Project: abs, Root: root, Created: float64(time.Now().Unix())}
	// Fail before exposing a snapshot that the app cannot actually read.
	if info, statErr := os.Stat(root); statErr != nil || !info.IsDir() {
		_ = DeleteVSSSnapshot(snapshot.ID)
		if statErr != nil {
			return nil, fmt.Errorf("VSS 快照无法读取：%w", statErr)
		}
		return nil, fmt.Errorf("VSS 快照路径不是目录")
	}
	return snapshot, nil
}

func DeleteVSSSnapshot(id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	if !VSSElevated() {
		return fmt.Errorf("删除一致性快照需要管理员权限")
	}
	_, err := runVSSPowerShell(vssDeleteScript(id))
	return err
}

func vssCreateScript(volume string) string {
	volume = strings.ReplaceAll(volume, "'", "''")
	return fmt.Sprintf(`$ErrorActionPreference='Stop'
$class=[wmiclass]'Win32_ShadowCopy'
$r=$class.Create('%s','ClientAccessible')
if($r.ReturnValue -ne 0){ throw "VSS create failed: $($r.ReturnValue)" }
$s=Get-WmiObject Win32_ShadowCopy | Where-Object {$_.ID -eq $r.ShadowID} | Select-Object -First 1
if(-not $s){ throw 'VSS shadow not found' }
[pscustomobject]@{id=$s.ID;device=$s.DeviceObject;volume=$s.VolumeName} | ConvertTo-Json -Compress`, volume)
}

func vssDeleteScript(id string) string {
	id = strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`$ErrorActionPreference='Stop'
$s=Get-WmiObject Win32_ShadowCopy | Where-Object {$_.ID -eq '%s'} | Select-Object -First 1
if($s){ $r=$s.Delete(); if($r.ReturnValue -ne 0){ throw "VSS delete failed: $($r.ReturnValue)" } }`, id)
}

func runVSSPowerShell(script string) ([]byte, error) {
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(powershell); err != nil {
		powershell = "powershell.exe"
	}
	cmd := exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("VSS 操作失败：%s", message)
	}
	return out, nil
}
