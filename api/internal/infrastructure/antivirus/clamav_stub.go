//go:build !cgo || !clamav

package antivirus

import "retromancy/api/internal/ports"

func newNativeClamAVEngine(_ string) ports.AntivirusEngine {
	return nil
}
