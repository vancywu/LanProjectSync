package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// ErrVSSNetworkPath marks a project that cannot be snapshotted because it
// lives on a UNC share or a mapped remote drive. Callers may fall back to a
// normal (non-snapshot) scan and tell the user that consistency is weaker.
var ErrVSSNetworkPath = errors.New("一致性快照不支持网络共享路径")

// VSSNetworkUnsupported recognizes both the typed local error and the older
// peer's text-only rejection, so an upgrade on one side still allows a safe
// non-snapshot fallback.
func VSSNetworkUnsupported(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrVSSNetworkPath) {
		return true
	}
	message := err.Error()
	return strings.Contains(message, "网络路径") || strings.Contains(message, "网络共享") || strings.Contains(message, "UNC")
}

// VSS operations are serialized machine-wide. Concurrent Create/Delete calls
// against the same volume are a known source of provider failures and orphaned
// shadow copies, and the app can receive pull snapshot requests concurrently.
var vssOperationSlot = make(chan struct{}, 1)

func acquireVSSOperation(ctx context.Context) error {
	select {
	case vssOperationSlot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("一致性快照操作已取消：%w", ctx.Err())
	}
}

func releaseVSSOperation() { <-vssOperationSlot }

// VSSSnapshot describes a Windows Volume Shadow Copy holding one project.
// The snapshot is immutable: files created, appended or overwritten after its
// creation are not visible through Root.
type VSSSnapshot struct {
	SchemaVersion int     `json:"schema_version,omitempty"`
	ID            string  `json:"id"`
	Device        string  `json:"device"`
	Volume        string  `json:"volume"`
	Project       string  `json:"project"`
	Root          string  `json:"root"`
	Created       float64 `json:"created"`
}

const SnapshotSchemaVersion = 1

type vssCreateResult struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Volume string `json:"volume"`
}

func VSSElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// vssNetworkPath covers both UNC paths and mapped drives. VSS snapshots the
// local volume containing a mapping, not the remote share's contents, so a
// mapped network project must use the same non-snapshot fallback as UNC.
func vssNetworkPath(abs string) bool {
	if strings.HasPrefix(abs, `\\?\UNC\`) {
		return true
	}
	normalized := strings.TrimPrefix(abs, `\\?\`)
	if strings.HasPrefix(normalized, `\\`) {
		return true
	}
	volume := filepath.VolumeName(normalized)
	if volume == "" {
		return false
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return false
	}
	return windows.GetDriveType(root) == windows.DRIVE_REMOTE
}

func CreateVSSSnapshot(projectPath string) (*VSSSnapshot, error) {
	return CreateVSSSnapshotContext(context.Background(), projectPath)
}

// CreateVSSSnapshotContext is the cancellable form used by request handling.
// A cancelled PowerShell process can still race with WMI, so callers should
// treat a cancelled create as "unknown until reconciled".
func CreateVSSSnapshotContext(ctx context.Context, projectPath string) (*VSSSnapshot, error) {
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return nil, err
	}
	if vssNetworkPath(abs) {
		return nil, fmt.Errorf("%w：%s", ErrVSSNetworkPath, abs)
	}
	if !VSSElevated() {
		return nil, fmt.Errorf("一致性快照需要管理员权限，请以管理员身份运行本软件")
	}
	volume := filepath.VolumeName(abs)
	if volume == "" {
		return nil, fmt.Errorf("项目路径不在可快照卷内")
	}
	volumeRoot := volume + `\`
	rel, err := filepath.Rel(volumeRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, `..\`) {
		return nil, fmt.Errorf("项目路径不在可快照卷内")
	}
	if err := acquireVSSOperation(ctx); err != nil {
		return nil, err
	}
	defer releaseVSSOperation()
	resultFile, tempErr := os.CreateTemp("", "lps-vss-result-*.json")
	if tempErr != nil {
		return nil, tempErr
	}
	resultPath := resultFile.Name()
	_ = resultFile.Close()
	_ = os.Remove(resultPath)
	defer os.Remove(resultPath)
	result, err := runVSSPowerShellContext(ctx, vssCreateScriptResult(volumeRoot, resultPath))
	if err != nil {
		// The PowerShell process may have been killed after WMI created the
		// shadow but before it printed JSON. The script writes a side-channel
		// result first so that cancellation can still clean up that shadow.
		if id := readVSSResultID(resultPath); id != "" {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_ = deleteVSSSnapshotLocked(cleanupCtx, id)
			cancel()
		}
		return nil, explainVSSFailure(err)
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
	snapshot := &VSSSnapshot{SchemaVersion: SnapshotSchemaVersion, ID: created.ID, Device: created.Device, Volume: created.Volume, Project: abs, Root: root, Created: float64(time.Now().Unix())}
	// Fail before exposing a snapshot that the app cannot actually read.
	if info, statErr := os.Stat(root); statErr != nil || !info.IsDir() {
		_ = deleteVSSSnapshotLocked(ctx, snapshot.ID)
		if statErr != nil {
			return nil, fmt.Errorf("VSS 快照无法读取：%w", statErr)
		}
		return nil, fmt.Errorf("VSS 快照路径不是目录")
	}
	return snapshot, nil
}

func DeleteVSSSnapshot(id string) error {
	return DeleteVSSSnapshotContext(context.Background(), id)
}

func DeleteVSSSnapshotContext(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	if !VSSElevated() {
		return fmt.Errorf("删除一致性快照需要管理员权限")
	}
	if err := acquireVSSOperation(ctx); err != nil {
		return err
	}
	defer releaseVSSOperation()
	return deleteVSSSnapshotLocked(ctx, id)
}

// deleteVSSSnapshotLocked is called while the VSS slot is held.
func deleteVSSSnapshotLocked(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	_, err := runVSSPowerShellContext(ctx, vssDeleteScript(id))
	return err
}

func explainVSSFailure(err error) error {
	message := err.Error()
	for _, code := range []string{
		"VSS create failed: 9",
		"VSS create failed: 8",
		"VSS create failed: 5",
		"VSS create failed: 6",
	} {
		if strings.Contains(message, code) {
			return fmt.Errorf("一致性快照创建失败（%s）。请确认项目位于本地 NTFS/ReFS 卷、卷影复制服务和磁盘空间正常，并导出诊断信息；原始错误：%w", code, err)
		}
	}
	return err
}

func vssCreateScript(volume string) string {
	return vssCreateScriptResult(volume, "")
}

func vssCreateScriptResult(volume, resultPath string) string {
	volume = strings.ReplaceAll(volume, "'", "''")
	resultPath = strings.ReplaceAll(resultPath, "'", "''")
	writeResult := ""
	if resultPath != "" {
		writeResult = fmt.Sprintf(`[IO.File]::WriteAllText('%s',$json)
`, resultPath)
	}
	return fmt.Sprintf(`$ErrorActionPreference='Stop'
$class=[wmiclass]'Win32_ShadowCopy'
$r=$class.Create('%s','ClientAccessible')
if($r.ReturnValue -ne 0){ throw "VSS create failed: $($r.ReturnValue)" }
$s=Get-WmiObject Win32_ShadowCopy | Where-Object {$_.ID -eq $r.ShadowID} | Select-Object -First 1
if(-not $s){ throw 'VSS shadow not found' }
$json=[pscustomobject]@{id=$s.ID;device=$s.DeviceObject;volume=$s.VolumeName} | ConvertTo-Json -Compress
%s$json`, volume, writeResult)
}

func readVSSResultID(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	first, last := strings.IndexByte(string(raw), '{'), strings.LastIndexByte(string(raw), '}')
	if first < 0 || last < first {
		return ""
	}
	var created vssCreateResult
	if json.Unmarshal(raw[first:last+1], &created) != nil {
		return ""
	}
	return created.ID
}

func vssDeleteScript(id string) string {
	id = strings.ReplaceAll(id, "'", "''")
	return fmt.Sprintf(`$ErrorActionPreference='Stop'
$s=Get-WmiObject Win32_ShadowCopy | Where-Object {$_.ID -eq '%s'} | Select-Object -First 1
if($s){ try { $s.Delete() } catch { throw "VSS delete failed: $($_.Exception.Message)" } }`, id)
}

func runVSSPowerShell(script string) ([]byte, error) {
	return runVSSPowerShellContext(context.Background(), script)
}

func runVSSPowerShellContext(ctx context.Context, script string) ([]byte, error) {
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(powershell); err != nil {
		powershell = "powershell.exe"
	}
	cmd := exec.CommandContext(ctx, powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("VSS 操作已取消：%w", ctx.Err())
	}
	if err != nil {
		message := strings.TrimSpace(string(out))
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("VSS 操作失败：%s", cleanVSSOutput(message))
	}
	return out, nil
}

func cleanVSSOutput(message string) string {
	for _, marker := range []string{"VSS create failed:", "VSS delete failed:"} {
		if index := strings.Index(message, marker); index >= 0 {
			line := message[index:]
			if end := strings.IndexAny(line, "\r\n"); end >= 0 {
				line = line[:end]
			}
			return strings.TrimSpace(line)
		}
	}
	// Windows PowerShell error formatting is localized and can be emitted in a
	// non-UTF-8 console code page. Keep the raw text only when it is readable.
	if !utf8.ValidString(message) {
		return "PowerShell 错误输出编码不可读，请导出诊断信息"
	}
	return message
}

// VSSDiagnostics gathers the state support needs to distinguish a broken
// provider from a permissions or capacity problem. It is read-only except for
// starting no services and never deletes shadows.
func VSSDiagnostics(ctx context.Context) (string, error) {
	if !VSSElevated() {
		return "当前进程不是管理员，无法查询 VSS 详细信息。", nil
	}
	if err := acquireVSSOperation(ctx); err != nil {
		return "", err
	}
	defer releaseVSSOperation()
	script := `$ErrorActionPreference='SilentlyContinue'
"== VSS service =="
Get-Service VSS | Format-List Name,Status,StartType
"== providers =="
vssadmin list providers
"== writers =="
vssadmin list writers
"== shadows =="
vssadmin list shadows
"== storage =="
vssadmin list shadowstorage`
	out, err := runVSSPowerShellContext(ctx, script)
	if err != nil {
		return string(out), err
	}
	if len(out) > 256*1024 {
		out = out[:256*1024]
	}
	return string(out), nil
}
