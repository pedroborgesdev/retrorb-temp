package localai

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"retrorb/api/internal/domain"
)

const validMarkdown = "## Overview\nRace downhill on mountain bikes across steep tracks. Choose fictional riders and unlock professional cyclists.\n\n## Gameplay\nCompete in downhill cycling races.\n\n## Key Features\n- Mountain bike racing.\n- Unlockable riders."

func inputForTest() domain.DescriptionInput {
	return domain.DescriptionInput{Name: "Downhill Domination", Platform: "PlayStation 2", Description: "Downhill mountain bike racing on steep tracks with fictional riders and unlockable professional cyclists."}
}

func TestPromptAndValidator(t *testing.T) {
	in := inputForTest()
	messages := buildPrompt(in, false)
	if len(messages) != 2 || strings.Contains(messages[1].Content, "null") || strings.Contains(messages[1].Content, "Metadata:") {
		t.Fatalf("unexpected prompt: %+v", messages)
	}
	for _, tc := range []struct {
		name, text string
		valid      bool
	}{
		{"valid", validMarkdown, true},
		{"empty", "", false},
		{"unstructured", "A sufficiently long paragraph, but it does not have the required Markdown heading.", false},
		{"script", validMarkdown + "\n<script>alert(1)</script>", false},
		{"unsafe link", validMarkdown + "\n[Click](javascript:alert(1))", false},
		{"invented date", validMarkdown + "\nReleased in 2004.", false},
		{"repetition", validMarkdown + "\nMountain bike racing across steep tracks.\nMountain bike racing across steep tracks.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateDescription(tc.text, in)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected validation: %v", err)
			}
		})
	}
	richMarkdown := "## Overview\nDownhill Domination delivers fast arcade mountain bike racing across steep alpine peaks, rocky canyons, and forest trails. Built for PlayStation 2, the game captures high-speed momentum as riders carve sharp turns and launch off natural ramps.\n\nEach event challenges competitors to balance aggressive racing lines with stamina management, combat maneuvers, and trick combos that boost energy. Courses feature branching paths, destructible obstacles, and shifting terrain that reward precision and map knowledge across career and exhibition events.\n\n## Gameplay\nPlayers choose from fictional downhill specialists or unlockable professional cyclists and compete across multi-stage tournaments, time trials, and freeride runs. Landing mid-air tricks and knocking rivals off balance builds adrenaline, enabling faster attacks and bursts of speed toward the finish line.\n\n## Key Features\n- **Mountain Bike Combat**: Punch, kick, and throw water bottles to slow down rival riders on tight descents.\n- **Trick & Adrenaline System**: Chain mid-air stunts and clean landings to fill energy and power up racing attacks.\n- **Diverse Downhill Courses**: Navigate multi-path runs filled with jumps, cliffside drops, and natural hazards.\n- **Unlockable Pro Roster**: Progress through career championships to recruit real-world downhill athletes and upgraded bikes."
	if err := validateDescription(richMarkdown, in); err != nil {
		t.Fatalf("expected ~200-word structured description to validate, got: %v", err)
	}
	overlongWords := validMarkdown + "\n" + strings.Repeat("word ", 340)
	if validateDescription(overlongWords, in) == nil {
		t.Fatal("accepted overlong output above 360 words")
	}
	in.Description = strings.Repeat("x", 10000)
	if len(buildPrompt(in, false)[1].Content) > 3200 {
		t.Fatal("unbounded prompt")
	}
	in.Metadata.Players = new(int)
	*in.Metadata.Players = 2
	if validateDescription(validMarkdown+"\nSupports 4 players.", in) == nil {
		t.Fatal("accepted conflicting player count")
	}
	noCoop := false
	in.Metadata.Cooperative = &noCoop
	if strings.Contains(strings.ToLower(buildPrompt(in, false)[1].Content), "cooperative") {
		t.Fatal("negative metadata became a feature cue")
	}
	if validateDescription(validMarkdown+"\nEnjoy cooperative play.", in) == nil {
		t.Fatal("accepted conflicting cooperative play")
	}
	if validateDescription(validMarkdown+"\nExclusive to this platform.", in) == nil {
		t.Fatal("accepted unsupported exclusivity")
	}
	in.Metadata.ReleaseDate = "2008-09-23"
	in.Description += " Originally released in 2000."
	if validateDescription(validMarkdown+"\nReleased in 2000.", in) == nil {
		t.Fatal("accepted a historical release year for the wrong platform")
	}
	for _, tc := range []struct {
		lang, heading, text string
	}{
		{"pt-BR", "Visão Geral", "## Visão Geral\nCorra ladeira abaixo em trilhas íngremes com bicicletas de montanha e desbloqueie ciclistas profissionais."},
		{"es", "Resumen", "## Resumen\nCompite cuesta abajo en bicicletas de montaña por senderos empinados y desbloquea ciclistas profesionales."},
		{"de", "Überblick", "## Überblick\nRase auf steilen Bergpfaden mit Mountainbikes bergab und schalte professionelle Fahrer frei."},
	} {
		ptInput := in
		ptInput.Language = tc.lang
		msgs := buildPrompt(ptInput, false)
		if !strings.Contains(msgs[1].Content, "## "+tc.heading) {
			t.Fatalf("expected localized heading %q in prompt for %s", tc.heading, tc.lang)
		}
		if err := validateDescription(tc.text, ptInput); err != nil {
			t.Fatalf("expected localized output for %s to validate, got: %v", tc.lang, err)
		}
	}
}

func tarBytes(t *testing.T, name string, body []byte, link string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	h := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
	if link != "" {
		h.Typeflag = tar.TypeSymlink
		h.Linkname = link
		h.Size = 0
	}
	if err := tw.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	if len(body) > 0 {
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestArchiveRejectsTraversalAndEscapingSymlinks(t *testing.T) {
	for _, tc := range []struct{ name, path, link string }{
		{"parent", "../escape", ""}, {"absolute", "/tmp/escape", ""}, {"backslash", `..\escape`, ""}, {"symlink", "lib.so", "../../escape"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "a.tar.gz")
			os.WriteFile(p, tarBytes(t, tc.path, nil, tc.link), 0o600)
			if extractArchive(p, "tar.gz", filepath.Join(dir, "out")) == nil {
				t.Fatal("unsafe archive accepted")
			}
		})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("../escape")
	f.Write([]byte("bad"))
	zw.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.zip")
	os.WriteFile(path, buf.Bytes(), 0o600)
	if extractArchive(path, "zip", filepath.Join(dir, "out")) == nil {
		t.Fatal("unsafe ZIP accepted")
	}
}

func sha(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func TestInstallerVerifiesArtifactsAndSupportsRemoval(t *testing.T) {
	if _, ok := PinnedArtifacts().Runtimes[platformKey()]; !ok {
		t.Skip("unsupported test platform")
	}
	archive := tarBytes(t, "llama-test/llama-server", []byte("binary"), "")
	model := []byte("GGUF test model")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/runtime" {
			w.Write(archive)
		} else {
			w.Write(model)
		}
	}))
	defer srv.Close()
	i := newInstaller(t.TempDir())
	i.client = srv.Client()
	i.artifacts.RuntimeVersion = "test"
	i.artifacts.Runtimes[platformKey()] = Artifact{URL: srv.URL + "/runtime", SHA256: sha(archive), Format: "tar.gz"}
	i.artifacts.Model = Artifact{ID: "test", Filename: "model.gguf", URL: srv.URL + "/model", SHA256: sha(model), Size: int64(len(model))}
	if err := i.install(context.Background(), func(string, int) {}); err != nil {
		t.Fatal(err)
	}
	m, ok := i.installed()
	if !ok {
		t.Fatal("no complete install marker")
	}
	if err := i.verify(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(i.modelPath(), []byte("tampered model!"), 0o600)
	if i.verify(context.Background(), m) == nil {
		t.Fatal("tampered model passed verification")
	}
	// A corrupt download cannot produce an installation marker.
	j := newInstaller(t.TempDir())
	j.client = srv.Client()
	j.artifacts = i.artifacts
	j.artifacts.Model.SHA256 = strings.Repeat("0", 64)
	if j.install(context.Background(), func(string, int) {}) == nil {
		t.Fatal("bad checksum accepted")
	}
	if _, err := os.Stat(j.manifestPath()); !os.IsNotExist(err) {
		t.Fatal("partial download published")
	}
}

func TestInferenceRetriesInvalidOutputWithSimplerPrompt(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("invalid inference boundary")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["max_tokens"] != float64(localMaxTokens) || body["repeat_penalty"] != 1.18 || body["stream"] != false {
			t.Error("resource limits missing")
		}
		text := validMarkdown
		if calls.Add(1) == 1 {
			text = "invalid"
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}}})
	}))
	defer srv.Close()
	r := newRuntime(newInstaller(t.TempDir()))
	r.endpoint = srv.URL
	r.key = "test-secret"
	r.client = srv.Client()
	got, err := r.infer(context.Background(), inputForTest())
	if err != nil || got != validMarkdown || calls.Load() != 2 {
		t.Fatalf("retry failed: %v %q calls=%d", err, got, calls.Load())
	}
}

func TestInferenceRetriesBriefOutputForRichSource(t *testing.T) {
	richInput := domain.DescriptionInput{
		Name:     "The Legend of Zelda: The Minish Cap",
		Platform: "Game Boy Advance",
		Description: "Link shrinks down with the magical Minish Cap Ezlo to explore dungeons, solve puzzles using the Mole Mitts and Gust Jar, fuse Kinstones across Hyrule, and restore the Four Sword to rescue Princess Zelda from Vaati.",
	}
	fullOutput := "## Overview\nThe Legend of Zelda: The Minish Cap is a top-down action adventure on Game Boy Advance where Link teams up with the talking cap Ezlo to shrink to Minish size and rescue Princess Zelda from Vaati. Across Hyrule Town, forests, and ancient temples, players uncover hidden paths only accessible at miniature scale.\n\n## Gameplay\nPlayers explore interconnected dungeons, battle enemies with the Four Sword, and solve environmental puzzles by switching between normal and Minish size using portals. Fusing Kinstones with townsfolk opens secret caves, treasures, and upgrades across the overworld.\n\n## Key Features\n- **Minish Shrinking**: Shrink with Ezlo to cross tiny passages and speak with the Picori.\n- **Dungeon Tools**: Dig through dirt with Mole Mitts and manipulate objects with the Gust Jar.\n- **Kinstone Fusions**: Match mysterious stone halves to unlock hidden secrets."

	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := fullOutput
		if calls.Add(1) == 1 {
			text = validMarkdown
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}}})
	}))
	defer srv.Close()

	r := newRuntime(newInstaller(t.TempDir()))
	r.endpoint = srv.URL
	r.key = "test-secret"
	r.client = srv.Client()
	got, err := r.infer(context.Background(), richInput)
	if err != nil || got != fullOutput || calls.Load() != 2 {
		t.Fatalf("expected fuller retry output, got err=%v calls=%d len=%d", err, calls.Load(), len(got))
	}

	// If attempt 1 fails validation, infer falls back cleanly to the validated short description.
	var fallbackCalls atomic.Int32
	fallbackSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := "not valid markdown"
		if fallbackCalls.Add(1) == 1 {
			text = validMarkdown
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}}})
	}))
	defer fallbackSrv.Close()

	r2 := newRuntime(newInstaller(t.TempDir()))
	r2.endpoint = fallbackSrv.URL
	r2.key = "test-secret"
	r2.client = fallbackSrv.Client()
	gotFallback, err := r2.infer(context.Background(), richInput)
	if err != nil || gotFallback != validMarkdown || fallbackCalls.Load() != maxInferenceAttempts {
		t.Fatalf("expected fallback to short description after retries, got err=%v calls=%d", err, fallbackCalls.Load())
	}
}

func TestInferenceRetriesThreeTimesOnError(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n <= 3 {
			http.Error(w, "temporary error", http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message":       map[string]any{"role": "assistant", "content": validMarkdown},
				"finish_reason": "stop",
			}},
		})
	}))
	defer srv.Close()

	r := newRuntime(newInstaller(t.TempDir()))
	r.endpoint = srv.URL
	r.key = "test-secret"
	r.client = srv.Client()
	got, err := r.infer(context.Background(), inputForTest())
	if err != nil || got != validMarkdown || calls.Load() != 4 {
		t.Fatalf("expected 3 retries then success on attempt 4, got err=%v calls=%d", err, calls.Load())
	}

	var failCalls atomic.Int32
	failSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failCalls.Add(1)
		http.Error(w, "still failing", http.StatusBadGateway)
	}))
	defer failSrv.Close()

	rFail := newRuntime(newInstaller(t.TempDir()))
	rFail.endpoint = failSrv.URL
	rFail.key = "test-secret"
	rFail.client = failSrv.Client()
	if _, err := rFail.infer(context.Background(), inputForTest()); err == nil || failCalls.Load() != 4 {
		t.Fatalf("expected error after 4 total attempts (1 initial + 3 retries), got err=%v calls=%d", err, failCalls.Load())
	}
}

type fakeEngine struct {
	fn    func(context.Context, domain.DescriptionInput) (string, error)
	calls atomic.Int32
	stops atomic.Int32
}

func (f *fakeEngine) generate(ctx context.Context, in domain.DescriptionInput, _ domain.LocalAIOptions) (string, error) {
	f.calls.Add(1)
	return f.fn(ctx, in)
}
func (f *fakeEngine) Stop() error        { f.stops.Add(1); return nil }
func (f *fakeEngine) Running() bool      { return false }
func (f *fakeEngine) ResetVerification() {}

func testManager(t *testing.T, f *fakeEngine) *Manager {
	t.Helper()
	m := NewManager(Config{Dir: t.TempDir()}, nil)
	m.runtime = f
	m.hardware = func() domain.LocalAIHardware {
		return domain.LocalAIHardware{Compatible: true, AvailableMemoryBytes: 2 << 30}
	}
	i := m.installer
	i.artifacts.Model.Size = 4
	i.artifacts.Model.Filename = "model.gguf"
	os.MkdirAll(filepath.Join(i.dir, "models"), 0o755)
	os.WriteFile(i.modelPath(), []byte("GGUF"), 0o600)
	os.MkdirAll(filepath.Join(i.dir, "runtime"), 0o755)
	os.WriteFile(filepath.Join(i.dir, "runtime", "llama-server"), []byte("test"), 0o755)
	marker := installedManifest{RuntimeVersion: i.artifacts.RuntimeVersion, ModelSHA256: i.artifacts.Model.SHA256, Binary: "llama-server", RuntimeHashes: map[string]string{"llama-server": "unused-in-fake"}}
	os.MkdirAll(filepath.Dir(i.manifestPath()), 0o755)
	raw, _ := json.Marshal(marker)
	os.WriteFile(i.manifestPath(), raw, 0o600)
	t.Cleanup(func() { m.Close() })
	return m
}

func eventually(t *testing.T, fn func() bool) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for !fn() {
		if time.Now().After(until) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestQueueCoalescesAndOnlyCancelsAfterAllWaitersLeave(t *testing.T) {
	gate := make(chan struct{})
	f := &fakeEngine{fn: func(ctx context.Context, _ domain.DescriptionInput) (string, error) {
		select {
		case <-gate:
			return validMarkdown, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	m := testManager(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	one := make(chan error, 1)
	two := make(chan error, 1)
	go func() { _, err := m.Generate(ctx, inputForTest(), domain.LocalAIOptions{}); one <- err }()
	eventually(t, func() bool { return f.calls.Load() == 1 })
	go func() {
		r, err := m.Generate(context.Background(), inputForTest(), domain.LocalAIOptions{})
		if err == nil && !r.Available {
			err = fmt.Errorf("missing result")
		}
		two <- err
	}()
	eventually(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, j := range m.jobs {
			return j.waiters == 2
		}
		return false
	})
	cancel()
	if err := <-one; err != context.Canceled {
		t.Fatalf("cancellation lost: %v", err)
	}
	close(gate)
	if err := <-two; err != nil {
		t.Fatal(err)
	}
	if f.calls.Load() != 1 {
		t.Fatal("duplicate inference")
	}
}

func TestQueueUsesOneWorkerAndPrioritizesNewestViewedGame(t *testing.T) {
	entered := make(chan string, 3)
	release := make(chan struct{})
	f := &fakeEngine{fn: func(ctx context.Context, in domain.DescriptionInput) (string, error) {
		entered <- in.Name
		select {
		case <-release:
			return validMarkdown, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	m := testManager(t, f)
	call := func(name string) {
		in := inputForTest()
		in.Name = name
		m.Generate(context.Background(), in, domain.LocalAIOptions{})
	}
	go call("first")
	if name := <-entered; name != "first" {
		t.Fatal(name)
	}
	go call("old")
	eventually(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.pending) == 1 })
	go call("current")
	eventually(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.pending) == 2 })
	if f.calls.Load() != 1 {
		t.Fatal("parallel generation")
	}
	release <- struct{}{}
	if name := <-entered; name != "current" {
		t.Fatalf("did not prioritize viewed game: %s", name)
	}
	release <- struct{}{}
	if name := <-entered; name != "old" {
		t.Fatal(name)
	}
	release <- struct{}{}
	eventually(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.jobs) == 0 })
}

func TestResourceGuardsAndGameLaunch(t *testing.T) {
	f := &fakeEngine{fn: func(ctx context.Context, _ domain.DescriptionInput) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}}
	m := testManager(t, f)
	m.hardware = func() domain.LocalAIHardware {
		return domain.LocalAIHardware{Compatible: true, AvailableMemoryBytes: 100}
	}
	resp, err := m.Generate(context.Background(), inputForTest(), domain.LocalAIOptions{})
	if err != nil || resp.Reason != "low_memory" || f.calls.Load() != 0 {
		t.Fatalf("memory guard failed: %+v %v", resp, err)
	}
	m.hardware = func() domain.LocalAIHardware {
		return domain.LocalAIHardware{Compatible: true, AvailableMemoryBytes: 2 << 30}
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.Generate(context.Background(), inputForTest(), domain.LocalAIOptions{})
		done <- err
	}()
	eventually(t, func() bool { return f.calls.Load() == 1 })
	m.BeforeGameLaunch()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("game launch did not cancel inference")
	}
	resp, err = m.Generate(context.Background(), inputForTest(), domain.LocalAIOptions{})
	if err != nil || resp.Reason != "paused" {
		t.Fatalf("gaming guard failed: %+v %v", resp, err)
	}
	if f.stops.Load() == 0 {
		t.Fatal("engine not unloaded")
	}
	if err = m.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if m.Status().Installed {
		t.Fatal("engine still installed")
	}
}

func TestInferenceGracefullyTrimsTruncatedFallback(t *testing.T) {
	var calls atomic.Int32
	partialButValid := validMarkdown + "\n\nThis unfinished sentence keeps going without a period"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message":       map[string]any{"role": "assistant", "content": partialButValid},
				"finish_reason": "length",
			}},
		})
	}))
	defer srv.Close()

	r := newRuntime(newInstaller(t.TempDir()))
	r.endpoint = srv.URL
	r.key = "test-secret"
	r.client = srv.Client()
	got, err := r.infer(context.Background(), inputForTest())
	if err != nil || got != validMarkdown || calls.Load() != maxInferenceAttempts {
		t.Fatalf("expected trimmed fallback %q after %d attempts, got err=%v got=%q calls=%d", validMarkdown, maxInferenceAttempts, err, got, calls.Load())
	}

	var invalidCalls atomic.Int32
	invalidSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		invalidCalls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message":       map[string]any{"role": "assistant", "content": "## Overview\ntoo short"},
				"finish_reason": "length",
			}},
		})
	}))
	defer invalidSrv.Close()

	rInvalid := newRuntime(newInstaller(t.TempDir()))
	rInvalid.endpoint = invalidSrv.URL
	rInvalid.key = "test-secret"
	rInvalid.client = invalidSrv.Client()
	if _, err := rInvalid.infer(context.Background(), inputForTest()); err == nil || invalidCalls.Load() != maxInferenceAttempts {
		t.Fatalf("expected error on unrecoverable truncated output after %d attempts, got err=%v calls=%d", maxInferenceAttempts, err, invalidCalls.Load())
	}
}
