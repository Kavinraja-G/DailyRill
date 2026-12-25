//go:build !linux && !darwin

package store

// OnNetworkShare cannot tell on this platform.
func OnNetworkShare(string) bool { return false }
