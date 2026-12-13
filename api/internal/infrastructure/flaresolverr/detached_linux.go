package flaresolverr

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Chrome uses setsid(), so killing only the FlareSolverr process group is not
// enough. Match the per-instance inherited marker, never executable names.
func stopDetachedBrowsers(owner string) error {
	deadline := time.Now().Add(5 * time.Second)
	marker := []byte("RETRORB_FLARE_OWNER=" + owner)
	for {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		alive := false
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil || pid == os.Getpid() {
				continue
			}
			dir := filepath.Join("/proc", entry.Name())
			env, err := os.ReadFile(filepath.Join(dir, "environ"))
			if err != nil {
				continue
			}
			for _, item := range bytes.Split(env, []byte{0}) {
				if !bytes.Equal(item, marker) {
					continue
				}
				stat, _ := os.ReadFile(filepath.Join(dir, "stat"))
				if i := strings.LastIndexByte(string(stat), ')'); i >= 0 && strings.HasPrefix(string(stat)[i+1:], " Z") {
					break
				}
				alive = true
				if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
					return err
				}
				break
			}
		}
		if !alive {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("owned browser processes did not exit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
