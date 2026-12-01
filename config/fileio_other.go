//go:build !windows

package config

func isTransientShareError(error) bool { return false }
