package papilot

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func (m *Manager) backupDatabase(ctx context.Context) (string, error) {
	database := filepath.Join(m.dataDir, "papilot.sqlite")
	info, err := os.Stat(database)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Papilot 数据库不是普通文件：%s", database)
	}
	backup := filepath.Join(m.root, "rollback", "database-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := os.MkdirAll(backup, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"papilot.sqlite", "papilot.sqlite-wal"} {
		if err := ctx.Err(); err != nil {
			os.RemoveAll(backup)
			return "", err
		}
		source := filepath.Join(m.dataDir, name)
		info, err := os.Stat(source)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			os.RemoveAll(backup)
			return "", err
		}
		if !info.Mode().IsRegular() {
			os.RemoveAll(backup)
			return "", fmt.Errorf("Papilot 数据文件格式无效：%s", name)
		}
		if err := copyFileContext(ctx, source, filepath.Join(backup, name)); err != nil {
			os.RemoveAll(backup)
			return "", fmt.Errorf("备份 Papilot 数据失败：%w", err)
		}
	}
	return backup, nil
}

func (m *Manager) restoreDatabase(backup string) error {
	names := []string{"papilot.sqlite", "papilot.sqlite-wal"}
	staged := make(map[string]string, len(names))
	if backup != "" {
		stage, err := os.MkdirTemp(m.dataDir, ".restore-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		for _, name := range names {
			target := filepath.Join(stage, name)
			err := copyFileContext(context.Background(), filepath.Join(backup, name), target)
			if name == "papilot.sqlite-wal" && os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			staged[name] = target
		}
	}
	for _, name := range append(names, "papilot.sqlite-shm") {
		destination := filepath.Join(m.dataDir, name)
		if source := staged[name]; source != "" {
			if err := os.Rename(source, destination); err != nil {
				return err
			}
		} else if err := os.Remove(destination); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func copyFileContext(ctx context.Context, source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, contextReader{ctx: ctx, reader: input})
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
