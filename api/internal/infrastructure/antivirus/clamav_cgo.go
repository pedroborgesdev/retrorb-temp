//go:build cgo && clamav

package antivirus

/*
#cgo pkg-config: libclamav
#include <clamav.h>
#include <stdlib.h>

static unsigned int retrorb_scan_options_standard() {
	struct cl_scan_options opts;
	opts.general = CL_SCAN_GENERAL_ALLMATCHES;
	opts.parse = CL_SCAN_PARSE_ARCHIVE | CL_SCAN_PARSE_ELF | CL_SCAN_PARSE_PDF | CL_SCAN_PARSE_PE | CL_SCAN_PARSE_OLE2;
	opts.heuristic = 0;
	opts.mail = 0;
	opts.dev = 0;
	return 0;
}

static cl_error_t retrorb_cl_scanfile(const char *path, const char **virname, unsigned long int *scanned, const struct cl_engine *engine) {
	struct cl_scan_options opts;
	opts.general = 0;
	opts.parse = ~0U;
	opts.heuristic = 0;
	opts.mail = 0;
	opts.dev = 0;
	return cl_scanfile(path, virname, scanned, engine, &opts);
}
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

type nativeClamAVEngine struct {
	dbDir     string
	mu        sync.RWMutex
	engine    *C.struct_cl_engine
	sigs      uint
	dbVersion string
}

var (
	clamInitOnce sync.Once
	clamInitErr  error
)

func newNativeClamAVEngine(dbDir string) ports.AntivirusEngine {
	return &nativeClamAVEngine{dbDir: dbDir}
}

func (c *nativeClamAVEngine) Name() string    { return "libclamav" }
func (c *nativeClamAVEngine) Version() string { return C.GoString(C.cl_retver()) }

func (c *nativeClamAVEngine) DatabaseVersion() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.dbVersion == "" {
		return "unloaded"
	}
	return c.dbVersion
}

func (c *nativeClamAVEngine) Available() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.engine != nil
}

func (c *nativeClamAVEngine) Initialize(_ context.Context) error {
	clamInitOnce.Do(func() {
		if rc := C.cl_init(C.CL_INIT_DEFAULT); rc != C.CL_SUCCESS {
			clamInitErr = fmt.Errorf("cl_init failed: %s", C.GoString(C.cl_strerror(rc)))
		}
	})
	if clamInitErr != nil {
		return clamInitErr
	}
	return c.loadAndSwap()
}

func (c *nativeClamAVEngine) ReloadDatabase(_ context.Context) error {
	return c.loadAndSwap()
}

func (c *nativeClamAVEngine) loadAndSwap() error {
	if _, err := os.Stat(c.dbDir); err != nil {
		return fmt.Errorf("clamav db dir unavailable: %w", err)
	}
	entries, err := os.ReadDir(c.dbDir)
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("no clamav signature databases in %s", c.dbDir)
	}

	eng := C.cl_engine_new()
	if eng == nil {
		return fmt.Errorf("cl_engine_new returned nil")
	}

	// Guard against decompression bombs and oversized archive recursion.
	_ = C.cl_engine_set_num(eng, C.CL_ENGINE_MAX_FILESIZE, 1024*1024*1024)
	_ = C.cl_engine_set_num(eng, C.CL_ENGINE_MAX_SCANSIZE, 1024*1024*1024)
	_ = C.cl_engine_set_num(eng, C.CL_ENGINE_MAX_RECURSION, 16)
	_ = C.cl_engine_set_num(eng, C.CL_ENGINE_MAX_FILES, 10000)

	cDir := C.CString(filepath.Clean(c.dbDir))
	defer C.free(unsafe.Pointer(cDir))

	var sigs C.uint
	if rc := C.cl_load(cDir, eng, &sigs, C.CL_DB_STDOPT); rc != C.CL_SUCCESS {
		C.cl_engine_free(eng)
		return fmt.Errorf("cl_load failed: %s", C.GoString(C.cl_strerror(rc)))
	}
	if rc := C.cl_engine_compile(eng); rc != C.CL_SUCCESS {
		C.cl_engine_free(eng)
		return fmt.Errorf("cl_engine_compile failed: %s", C.GoString(C.cl_strerror(rc)))
	}

	c.mu.Lock()
	old := c.engine
	c.engine = eng
	c.sigs = uint(sigs)
	c.dbVersion = fmt.Sprintf("sigs:%d", sigs)
	c.mu.Unlock()

	if old != nil {
		C.cl_engine_free(old)
	}
	return nil
}

func (c *nativeClamAVEngine) ScanFile(_ context.Context, path string) (domain.AntivirusReport, error) {
	start := time.Now()
	sha, _, shaErr := computeFileSHA256(path)
	if shaErr != nil {
		errStr := shaErr.Error()
		now := time.Now().UTC().Format(time.RFC3339)
		return domain.AntivirusReport{
			Status:        domain.AVStatusError,
			Engine:        c.Name(),
			EngineVersion: c.Version(),
			ScanComplete:  false,
			ScannedAt:     &now,
			Error:         &errStr,
		}, shaErr
	}

	c.mu.RLock()
	eng := c.engine
	dbVer := c.dbVersion
	c.mu.RUnlock()

	if eng == nil {
		errMsg := "engine libclamav não inicializada"
		now := time.Now().UTC().Format(time.RFC3339)
		return domain.AntivirusReport{
			Status:          domain.AVStatusInconclusive,
			Engine:          c.Name(),
			EngineVersion:   c.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanComplete:    false,
			ScannedAt:       &now,
			Error:           &errMsg,
		}, fmt.Errorf("%s", errMsg)
	}

	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	var virName *C.char
	var scanned C.ulong
	rc := C.retrorb_cl_scanfile(cPath, &virName, &scanned, eng)
	durMs := time.Since(start).Milliseconds()
	now := time.Now().UTC().Format(time.RFC3339)

	switch rc {
	case C.CL_CLEAN:
		return domain.AntivirusReport{
			Status:          domain.AVStatusClean,
			Engine:          c.Name(),
			EngineVersion:   c.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanDurationMs:  durMs,
			ScanComplete:    true,
			ScannedAt:       &now,
		}, nil
	case C.CL_VIRUS:
		threat := "Detected.Threat"
		if virName != nil {
			threat = C.GoString(virName)
		}
		return domain.AntivirusReport{
			Status:          domain.AVStatusInfected,
			ThreatName:      &threat,
			Engine:          c.Name(),
			EngineVersion:   c.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanDurationMs:  durMs,
			ScanComplete:    true,
			ScannedAt:       &now,
		}, nil
	default:
		errMsg := C.GoString(C.cl_strerror(rc))
		return domain.AntivirusReport{
			Status:          domain.AVStatusInconclusive,
			Engine:          c.Name(),
			EngineVersion:   c.Version(),
			DatabaseVersion: dbVer,
			SHA256:          sha,
			ScanDurationMs:  durMs,
			ScanComplete:    false,
			ScannedAt:       &now,
			Error:           &errMsg,
		}, fmt.Errorf("libclamav scan error: %s", errMsg)
	}
}

func (c *nativeClamAVEngine) Close() error {
	c.mu.Lock()
	eng := c.engine
	c.engine = nil
	c.mu.Unlock()
	if eng != nil {
		C.cl_engine_free(eng)
	}
	return nil
}
