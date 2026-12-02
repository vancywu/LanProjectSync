package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ApplyFailure describes one target file that could not be applied after the
// bounded retries. It is deliberately separate from transfer failures: the
// file is already staged and verified, only the final local rename/delete was
// blocked (normally by another process holding the target open).
type ApplyFailure struct {
	Path      string `json:"path"`
	Op        string `json:"op"`
	Error     string `json:"error"`
	Attempts  int    `json:"attempts"`
	Retryable bool   `json:"retryable"`
	// Changed marks a target that was modified after the check and therefore
	// skipped instead of overwritten. It is not retryable: retrying would
	// overwrite the newer content the guard exists to protect.
	Changed bool `json:"changed,omitempty"`
}

// RetryRecord keeps the remaining actions and the staged files needed to retry
// them after the user closes the program holding the target. It lives in the
// data directory rather than in the project, so project scans never see it.
type RetryRecord struct {
	ID         string         `json:"id"`
	Root       string         `json:"root"`
	Created    float64        `json:"created"`
	Updated    float64        `json:"updated"`
	Backup     bool           `json:"backup"`
	Standalone bool           `json:"standalone"`
	Plan       Plan           `json:"plan"`
	Failures   []ApplyFailure `json:"failures"`
}

// RetryView is the compact form exposed to the UI; it never includes the full
// plan or file contents.
type RetryView struct {
	ID       string         `json:"id"`
	Root     string         `json:"root"`
	Created  float64        `json:"created"`
	Updated  float64        `json:"updated"`
	Count    int            `json:"count"`
	Failures []ApplyFailure `json:"failures"`
}

func retryPath(data, id string) string {
	return filepath.Join(data, "retries", id+".json")
}

func validRetryID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}

// RetryExists reports whether a job has a preserved retry batch. Callers use
// this before deleting the staging directory.
func RetryExists(data, id string) bool {
	if !validRetryID(id) {
		return false
	}
	_, err := os.Stat(retryPath(data, id))
	return err == nil
}

func HasPendingRetry(data, root string) bool {
	paths, _ := filepath.Glob(filepath.Join(data, "retries", "*.json"))
	root = filepath.Clean(root)
	for _, name := range paths {
		id := strings.TrimSuffix(filepath.Base(name), ".json")
		record, err := loadRetryRecord(data, id)
		if err != nil || !sameNativePath(record.Root, root) {
			continue
		}
		// A project on a disconnected drive is still pending. A stage missing
		// from a present project has no files left for the retry to apply.
		if stage, err := StageDir(record.Root, id); err == nil {
			if _, err := os.Stat(stage); os.IsNotExist(err) {
				if info, err := os.Stat(record.Root); err == nil && info.IsDir() {
					continue
				}
			}
		}
		return true
	}
	return false
}

func RetryRoot(data, id string) (string, error) {
	record, err := loadRetryRecord(data, id)
	return record.Root, err
}

func failureCount(failures []ApplyFailure) int {
	count := 0
	for _, failure := range failures {
		if failure.Op != "retry" && failure.Retryable {
			count++
		}
	}
	return count
}

// changedCount counts targets skipped because they changed after the check.
// They are reported separately: they are not blocked files and cannot be retried.
func changedCount(failures []ApplyFailure) int {
	count := 0
	for _, failure := range failures {
		if failure.Changed {
			count++
		}
	}
	return count
}

func saveRetryRecord(data string, record RetryRecord) error {
	if len(record.Plan.Actions) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(data, "retries"), 0700); err != nil {
		return err
	}
	var old RetryRecord
	if raw, err := os.ReadFile(retryPath(data, record.ID)); err == nil {
		if json.Unmarshal(raw, &old) == nil && old.Created > 0 {
			record.Created = old.Created
		}
	}
	if record.Created == 0 {
		record.Created = Now()
	}
	record.Updated = Now()
	return AtomicJSON(retryPath(data, record.ID), record)
}

func loadRetryRecord(data, id string) (RetryRecord, error) {
	var record RetryRecord
	if !validRetryID(id) {
		return record, fmt.Errorf("失败文件批次编号无效")
	}
	raw, err := os.ReadFile(retryPath(data, id))
	if err != nil {
		return record, err
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		return record, err
	}
	if record.ID == "" {
		record.ID = id
	}
	if record.ID != id || record.Root == "" || len(record.Plan.Actions) == 0 {
		return record, fmt.Errorf("失败文件记录无效")
	}
	return record, nil
}

// ListRetryViews lists preserved failed batches. It is intentionally
// read-only and tolerates records left by an interrupted older version.
func ListRetryViews(data string) []RetryView {
	entries, err := os.ReadDir(filepath.Join(data, "retries"))
	if err != nil {
		return []RetryView{}
	}
	out := make([]RetryView, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		record, err := loadRetryRecord(data, id)
		if err != nil || len(record.Failures) == 0 {
			continue
		}
		view := RetryView{ID: record.ID, Root: record.Root, Created: record.Created, Updated: record.Updated, Count: len(record.Failures)}
		limit := len(record.Failures)
		if limit > 100 {
			limit = 100
		}
		view.Failures = append([]ApplyFailure(nil), record.Failures[:limit]...)
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// retryPlan keeps only actions that failed while still producing a plan that
// passes ValidatePlan. Source/Target are narrowed to the failed paths so the
// validator does not expect the already-applied files again.
func retryPlan(p Plan, failures []ApplyFailure) (Plan, bool) {
	failed := map[string]bool{}
	for _, failure := range failures {
		if failure.Retryable && failure.Op != "retry" && failure.Path != "" {
			failed[failure.Path] = true
		}
	}
	if len(failed) == 0 {
		return Plan{}, false
	}
	out := Plan{
		Quick:      p.Quick,
		NoBulk:     true,
		Source:     Manifest{},
		Target:     Manifest{},
		Selections: append([]string(nil), p.Selections...),
		Mirror:     p.Mirror,
		Skipped:    append([]string(nil), p.Skipped...),
		Actions:    make([]Action, 0, len(failed)),
	}
	for _, action := range p.Actions {
		if !failed[action.Path] {
			continue
		}
		if entry, ok := p.Source[action.Path]; ok && (action.Op == "copy" || action.Op == "mkdir") {
			out.Source[action.Path] = entry
		}
		if entry, ok := p.Target[action.Path]; ok {
			out.Target[action.Path] = entry
		}
		out.Actions = append(out.Actions, action)
	}
	if len(out.Actions) == 0 || ValidatePlan(out, false) != nil {
		return Plan{}, false
	}
	return out, true
}

// RetryApply retries only the preserved failed actions, reusing the staging
// files that were never applied. A successful retry removes the retry record;
// another failure updates it and keeps the remaining files staged.
func RetryApply(ctx context.Context, data, id string, cache *Cache, report Reporter) (string, []ApplyFailure, error) {
	record, err := loadRetryRecord(data, id)
	if err != nil {
		return "", nil, err
	}
	if err := checkRetryRecovery(data, id); err != nil {
		return "", nil, err
	}
	stage, err := StageDir(record.Root, id)
	if err != nil {
		return "", nil, err
	}
	if info, statErr := os.Stat(stage); statErr != nil || !info.IsDir() {
		if os.IsNotExist(statErr) {
			if root, err := os.Stat(record.Root); err == nil && root.IsDir() {
				if err := os.Remove(retryPath(data, id)); err != nil && !os.IsNotExist(err) {
					return "", nil, err
				}
			}
		}
		return "", nil, fmt.Errorf("失败文件暂存区已不存在，请重新同步")
	}
	// The original backup already covers these paths. The retry uses its own
	// temporary rollback while consuming the original job's stage.
	var failures []ApplyFailure
	result, err := applyWithBackup(applyOptions{
		ctx: ctx, root: record.Root, data: data, id: ID(), stageID: id,
		plan: record.Plan, standalone: record.Standalone, retryBackup: record.Backup,
		report: report, failures: &failures,
	})
	if err != nil {
		return result, nil, err
	}
	if !RetryExists(data, id) && !record.Backup {
		_ = os.RemoveAll(filepath.Join(data, "backups", id))
	}
	return result, failures, nil
}

// DiscardRetry removes the preserved retry batch and its staging files. It
// does not touch project files or a retained old-version backup.
func DiscardRetry(data, id string) error {
	record, err := loadRetryRecord(data, id)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := checkRetryRecovery(data, id); err != nil {
		return err
	}
	cleanupStage(data, record.Root, id)
	if err = os.Remove(retryPath(data, id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	// Without backup history the journal has no value after a safe discard.
	// Keep it when backups are enabled so the old versions remain recoverable.
	if !record.Backup {
		_ = os.RemoveAll(filepath.Join(data, "backups", id))
	}
	return nil
}

func checkRetryRecovery(data, id string) error {
	original := filepath.Join(data, "backups", id, "journal.json")
	records, err := filepath.Glob(filepath.Join(data, "backups", "*", "journal.json"))
	if err != nil {
		return err
	}
	for _, name := range records {
		raw, err := os.ReadFile(name)
		if err != nil {
			if name == original && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		var journal Journal
		if err := json.Unmarshal(raw, &journal); err != nil {
			if name == original {
				return fmt.Errorf("失败文件恢复记录损坏：%w", err)
			}
			continue
		}
		if name != original && journal.StageID != id {
			continue
		}
		switch journal.State {
		case "applying", "restoring", "recovery_required":
			return fmt.Errorf("该批次仍在恢复中，请先处理历史页的恢复项")
		}
	}
	return nil
}

// detachStageRegistry keeps a partial stage from being swept by
// CleanupStaleStages after a restart. The retry record is now the owner.
func detachStageRegistry(data, id string) error {
	return os.RemoveAll(filepath.Join(data, "staging", id))
}

// Wait for a short bounded interval before retrying a locked target. The
// caller still records a failure after these attempts so the user can close
// the holding program and retry later. The budget is shared by the whole apply
// so a tree full of locked Office files cannot spend a second on every file.
var applyRetryDelays = []time.Duration{120 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond}

const (
	applyRetryBudget    = 3 * time.Second
	applyRetryMaxBudget = 30 * time.Second
)

type retryBudget struct {
	mu        sync.Mutex
	remaining time.Duration
}

func newRetryBudget() *retryBudget {
	return &retryBudget{remaining: applyRetryBudget}
}

func newRetryBudgetWith(limit time.Duration) *retryBudget {
	if limit <= 0 {
		limit = applyRetryBudget
	}
	return &retryBudget{remaining: limit}
}

func newApplyRetryBudget(actionCount int) *retryBudget {
	if actionCount < 2000 {
		return newRetryBudget()
	}
	scaled := time.Duration(actionCount/2000+1) * applyRetryBudget
	return newRetryBudgetWith(min(applyRetryMaxBudget, scaled))
}

func (b *retryBudget) reserve(delay time.Duration) (time.Duration, bool) {
	if b == nil {
		return 0, true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remaining <= 0 {
		return 0, false
	}
	delay = min(delay, b.remaining)
	b.remaining -= delay
	return delay, true
}

func isNotDirectoryError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errParentNotDir) || isOSNotDirectoryError(err) {
		return true
	}
	var pathErr *os.PathError
	return errors.As(err, &pathErr) && pathErr.Err != nil && pathErr.Err.Error() == "not a directory"
}

func retryFileAction(ctx context.Context, budget *retryBudget, action func() error) (int, error) {
	attempts := 0
	for {
		if err := ContextError(ctx); err != nil {
			return attempts, err
		}
		attempts++
		err := action()
		if err == nil {
			return attempts, nil
		}
		if !retryableFileError(err) || attempts > len(applyRetryDelays) {
			return attempts, err
		}
		delay, ok := budget.reserve(applyRetryDelays[attempts-1])
		if !ok {
			return attempts, err
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return attempts, ContextError(ctx)
			case <-timer.C:
			}
		}
	}
}
