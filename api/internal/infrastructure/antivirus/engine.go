package antivirus

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"retrorb/api/internal/ports"
)

const eicarSignature = "X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + "EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*"

// NewDefaultEngine returns the native libclamav CGO engine when compiled with `-tags clamav`
// and local signatures exist; otherwise it returns the built-in pure-Go streaming security engine.
func NewDefaultEngine(dbDir string, runtimeDirs ...string) ports.AntivirusEngine {
	clamDir := filepath.Join(filepath.Dir(filepath.Dir(dbDir)), "resources", "clamav")
	if len(runtimeDirs) > 0 && strings.TrimSpace(runtimeDirs[0]) != "" {
		clamDir = runtimeDirs[0]
	}
	managed := NewCommandEngine(clamDir, dbDir).(*CommandEngine)
	if managed.Installed() && hasClamDatabase(dbDir) {
		return managed
	}
	if native := newNativeClamAVEngine(dbDir); native != nil {
		return native
	}
	return NewBuiltinEngine(dbDir)
}

func computeFileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 64*1024)
	n, err := io.CopyBuffer(h, f, buf)
	if err != nil {
		return "", n, err
	}
	return strings.ToLower(hex.EncodeToString(h.Sum(nil))), n, nil
}
