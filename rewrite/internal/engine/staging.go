package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func StageDir(root, id string) (string, error) {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", fmt.Errorf("任务编号无效")
	}
	return Safe(root, ".lps-transfer-"+id)
}

func createStage(data, root, id string, p Plan) error {
	if _, e := StageDir(root, id); e != nil {
		return e
	}
	projectFS, e := OpenSafeRoot(root)
	if e != nil {
		return e
	}
	defer projectFS.Close()
	free, e := diskFree(root)
	if e != nil {
		return e
	}
	need := Summary(p).Bytes
	const reserve = uint64(16 * Chunk)
	if need < 0 || free < reserve || uint64(need) > free-reserve {
		return fmt.Errorf("磁盘空间不足")
	}
	if e = asUser(func() error { return projectFS.Mkdir(".lps-transfer-"+id, 0700) }); e != nil && !os.IsExist(e) {
		return e
	}
	return AtomicJSON(filepath.Join(data, "staging", id, "external.json"), map[string]string{"root": root, "job_id": id})
}

func cleanupStage(data, root, id string) {
	if len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" {
		if projectFS, e := OpenSafeRoot(root); e == nil {
			_ = projectFS.RemoveAll(".lps-transfer-" + id)
			projectFS.Close()
		}
	}
	os.RemoveAll(filepath.Join(data, "staging", id))
}

// CleanupTransferStage releases a pull's resume stage. A partial apply may
// already have handed the same stage to the failed-file retry record.
func CleanupTransferStage(data, root, id string) {
	if !RetryExists(data, id) {
		cleanupStage(data, root, id)
	}
}
