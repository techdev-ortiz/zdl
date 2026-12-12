package client

import (
	"os"
	"time"
)

func statMode(path string) (os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func timeDuration(seconds int) time.Duration {
	return time.Duration(seconds) * time.Second
}
