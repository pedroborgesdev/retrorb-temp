package localai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"retrorb/api/internal/domain"
)

type engineRuntime struct {
	mu             sync.Mutex
	installer      *installer
	cmd            *exec.Cmd
	releaseProcess func()
	done           chan struct{}
	endpoint, key  string
	client         *http.Client
	running        atomic.Bool
	verified       bool
	threads        int
	idle           *time.Timer
	sequence       uint64
}

type engine interface {
	generate(context.Context, domain.DescriptionInput, domain.LocalAIOptions) (string, error)
	Stop() error
	Running() bool
	ResetVerification()
}

func (r *engineRuntime) Running() bool      { return r.running.Load() }
func (r *engineRuntime) ResetVerification() { r.mu.Lock(); r.verified = false; r.mu.Unlock() }

func newRuntime(i *installer) *engineRuntime {
	return &engineRuntime{installer: i, client: &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: GenerationTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (r *engineRuntime) startLocked(ctx context.Context, opts domain.LocalAIOptions) error {
	if r.cmd != nil {
		select {
		case <-r.done:
			r.stopLocked()
		default:
			if r.threads == opts.Threads {
				return nil
			}
			r.stopLocked()
		}
	}
	m, ok := r.installer.installed()
	if !ok {
		return fmt.Errorf("local AI is not installed")
	}
	if !r.verified {
		if err := r.installer.verify(ctx, m); err != nil {
			return err
		}
		r.verified = true
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	r.key = hex.EncodeToString(secret)
	r.endpoint = fmt.Sprintf("http://127.0.0.1:%d", port)
	binary := filepath.Join(r.installer.dir, "runtime", m.Binary)
	args := []string{"--model", r.installer.modelPath(), "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--ctx-size", "2048", "--threads", strconv.Itoa(opts.Threads), "--threads-batch", strconv.Itoa(opts.Threads), "--batch-size", "128", "--ubatch-size", "64", "--n-gpu-layers", "0", "--parallel", "1", "--cache-ram", "0", "--no-webui", "--prio", "-1", "--no-warmup"}
	cmd := exec.Command(binary, args...)
	cmd.Dir = filepath.Dir(binary)
	for _, env := range os.Environ() {
		name := strings.SplitN(env, "=", 2)[0]
		if !strings.HasPrefix(name, "LLAMA_") && name != "LD_LIBRARY_PATH" {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "LLAMA_API_KEY="+r.key, "LD_LIBRARY_PATH="+filepath.Dir(binary))
	configureProcess(cmd)
	logDir := filepath.Join(r.installer.dir, "logs")
	if err = os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(logDir, "inference.log")
	if st, e := os.Stat(logPath); e == nil && st.Size() > 4<<20 {
		_ = os.Remove(logPath + ".old")
		_ = os.Rename(logPath, logPath+".old")
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err = cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("start local AI: %w", err)
	}
	release, err := containProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		logFile.Close()
		return fmt.Errorf("contain local AI process: %w", err)
	}
	r.releaseProcess = release
	r.cmd = cmd
	r.done = make(chan struct{})
	r.threads = opts.Threads
	done := r.done
	go func() { _ = cmd.Wait(); logFile.Close(); r.running.Store(false); close(done) }()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			r.stopLocked()
			return ctx.Err()
		case <-done:
			r.stopLocked()
			return fmt.Errorf("local CPU runtime exited; see ai/logs/inference.log")
		case <-ticker.C:
		}
		healthCtx, cancel := context.WithTimeout(ctx, time.Second)
		req, _ := http.NewRequestWithContext(healthCtx, http.MethodGet, r.endpoint+"/health", nil)
		req.Header.Set("Authorization", "Bearer "+r.key)
		resp, e := r.client.Do(req)
		ready := e == nil && resp.StatusCode == http.StatusOK
		if resp != nil {
			resp.Body.Close()
		}
		cancel()
		if ready {
			r.running.Store(true)
			return nil
		}
	}
}

func (r *engineRuntime) stopLocked() {
	if r.idle != nil {
		r.idle.Stop()
		r.idle = nil
	}
	r.sequence++
	if r.cmd != nil {
		select {
		case <-r.done:
		default:
			_ = killProcess(r.cmd)
		}
		<-r.done
		if r.releaseProcess != nil {
			r.releaseProcess()
			r.releaseProcess = nil
		}
		r.cmd = nil
		r.done = nil
	}
	r.running.Store(false)
	r.key = ""
	r.endpoint = ""
}

func (r *engineRuntime) Stop() error { r.mu.Lock(); defer r.mu.Unlock(); r.stopLocked(); return nil }

func (r *engineRuntime) generate(ctx context.Context, input domain.DescriptionInput, opts domain.LocalAIOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sequence++
	if r.idle != nil {
		r.idle.Stop()
		r.idle = nil
	}
	if err := r.startLocked(ctx, opts); err != nil {
		return "", err
	}
	text, err := r.infer(ctx, input)
	if ctx.Err() != nil {
		r.stopLocked()
		return "", ctx.Err()
	}
	r.sequence++
	seq := r.sequence
	r.idle = time.AfterFunc(time.Duration(opts.IdleSeconds)*time.Second, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.sequence == seq {
			r.stopLocked()
		}
	})
	return text, err
}
