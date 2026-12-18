//go:build windows

package server

import "golang.org/x/sys/windows"

// diskUsage returns total/used/free bytes for the volume containing path,
// matching shutil.disk_usage semantics on Windows.
func diskUsage(path string) (total, used, free uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, 0, err
	}
	var freeAvail, totalBytes, totalFree uint64
	if err = windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0, 0, err
	}
	total = totalBytes
	used = totalBytes - totalFree
	free = freeAvail
	return total, used, free, nil
}
