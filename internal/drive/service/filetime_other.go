//go:build !darwin && !windows

package service

import (
	"os"
	"time"
)

func fileCreationTime(_ os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
