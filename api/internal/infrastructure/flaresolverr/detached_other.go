//go:build !linux

package flaresolverr

func stopDetachedBrowsers(string) error { return nil }
