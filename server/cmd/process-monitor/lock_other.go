//go:build !darwin && !linux

package main

import "fmt"

func processAlive(int) bool { return true }

func lock(path string) (func(), error) {
	return nil, fmt.Errorf("process monitor requires Linux systemd")
}
