//go:build !windows

package server

import "syscall"

// diskUsage returns total/used/free bytes for the filesystem containing path,
// matching shutil.disk_usage.
func diskUsage(path string) (total, used, free uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	bs := uint64(st.Bsize)
	total = st.Blocks * bs
	free = st.Bavail * bs
	used = total - st.Bfree*bs
	return total, used, free, nil
}
