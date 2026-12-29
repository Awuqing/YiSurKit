//go:build !linux && !darwin

package oxs

func FreeDisk(dir string) int64 { return -1 }
