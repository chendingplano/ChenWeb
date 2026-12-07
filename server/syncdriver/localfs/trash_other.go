//go:build !darwin && !linux

package localfs

import "errors"

// systemTrash is not built for this system yet (Windows' recycle bin needs the shell API), so
// deleted files go to the driver's own trash folder.
func systemTrash(path string) (string, error) {
	return "", errors.New("no system trash on this system")
}
