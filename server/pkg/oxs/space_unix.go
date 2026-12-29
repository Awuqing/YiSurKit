//go:build linux || darwin

package oxs

import "syscall"

// FreeDisk 返回节点所在磁盘对当前进程可用的空间。未创建的目录和远端节点返回 -1。
func FreeDisk(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
