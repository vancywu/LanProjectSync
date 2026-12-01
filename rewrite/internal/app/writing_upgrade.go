package app

import (
	"fmt"
	"os"
	"path/filepath"
)

func checkAyakaleafRetired(data string, legacyDirs []string) error {
	for _, root := range append([]string{data}, legacyDirs...) {
		path := filepath.Join(root, "integrations", "ayakaleaf-pro")
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		return fmt.Errorf("旧版论文写作环境仍在 %s。请用原版本和同一个数据目录打开“论文写作”，导出论文并执行“完全卸载”后再升级", path)
	}
	return nil
}
