//go:build !cgo || !clamav

package antivirus

import "retrorb/api/internal/ports"

func newNativeClamAVEngine(_ string) ports.AntivirusEngine {
	return nil
}
