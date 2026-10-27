package app

import (
	"io/fs"
)

// emptyFS 给没有前端资源的调用方（测试、自检）用：fs.Sub 与读取都会返回
// ErrNotExist，而不是 panic。
type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

// OpenFile 让 emptyFS 也满足 fs.SubFS 里可能用到的快速路径（不存在时同样报错）。
func (emptyFS) OpenFile(name string, _ int, _ fs.FileMode) (fs.File, error) {
	return nil, fs.ErrNotExist
}
