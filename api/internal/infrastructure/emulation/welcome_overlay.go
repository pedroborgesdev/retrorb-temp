package emulation

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxWelcomeBannerBase64Bytes = 1024 * 1024 // 1 MiB safety limit
	maxWelcomeBannerWidth       = 1920
	maxWelcomeBannerHeight      = 1080
)

type welcomeOverlaySpec struct {
	ConfigPath string
	UDPPort    int
}

func (s *welcomeOverlaySpec) configDirectives() map[string]string {
	if s == nil || s.ConfigPath == "" || s.UDPPort <= 0 {
		return nil
	}
	return map[string]string{
		"input_overlay_enable":       "true",
		"input_overlay":              s.ConfigPath,
		"input_overlay_opacity":      "1.000000",
		"input_overlay_hide_in_menu": "true",
		"input_overlay_auto_rotate":  "false",
		"input_overlay_auto_scale":   "false",
		"input_overlay_show_inputs":  "0",
		"network_cmd_enable":         "true",
		"network_cmd_port":           strconv.Itoa(s.UDPPort),
	}
}

// prepareWelcomeOverlay decodes the frontend-rendered branded toast PNG, writes 4 progressive
// fade frames plus a 1x1 transparent frame into <profileDir>/config/, creates retrorb-welcome.cfg,
// and reserves a free localhost UDP port for dismissing the banner smoothly via OVERLAY_NEXT.
func prepareWelcomeOverlay(profileDir, pngDataURL string, viewportAspect float64) (*welcomeOverlaySpec, error) {
	rawB64 := strings.TrimSpace(pngDataURL)
	if rawB64 == "" {
		return nil, fmt.Errorf("empty banner")
	}
	if idx := strings.Index(rawB64, ","); idx >= 0 {
		prefix := strings.ToLower(rawB64[:idx])
		if !strings.HasPrefix(prefix, "data:image/png") {
			return nil, fmt.Errorf("invalid banner format")
		}
		rawB64 = rawB64[idx+1:]
	}
	if len(rawB64) > maxWelcomeBannerBase64Bytes*2 {
		return nil, fmt.Errorf("banner exceeds maximum allowed size")
	}
	pngBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawB64))
	if err != nil {
		return nil, fmt.Errorf("decode banner base64: %w", err)
	}
	if len(pngBytes) > maxWelcomeBannerBase64Bytes {
		return nil, fmt.Errorf("banner PNG image exceeds 1 MiB")
	}

	srcImg, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode banner PNG: %w", err)
	}
	bounds := srcImg.Bounds()
	wPx, hPx := bounds.Dx(), bounds.Dy()
	if wPx <= 0 || hPx <= 0 || wPx > maxWelcomeBannerWidth || hPx > maxWelcomeBannerHeight {
		return nil, fmt.Errorf("invalid banner dimensions (%dx%d)", wPx, hPx)
	}

	configDir := filepath.Join(profileDir, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, err
	}

	// Write 4 fade frames (100%, 68%, 36%, 14%) and a 1x1 fully transparent frame as overlay4.
	fadeFactors := []float64{1.0, 0.68, 0.36, 0.14}
	for idx, factor := range fadeFactors {
		frameImg := scaleImageAlpha(srcImg, factor)
		outPath := filepath.Join(configDir, fmt.Sprintf("retrorb-welcome-%d.png", idx))
		if err := writePNGFile(outPath, frameImg); err != nil {
			return nil, err
		}
	}

	emptyImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	emptyImg.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
	if err := writePNGFile(filepath.Join(configDir, "retrorb-welcome-empty.png"), emptyImg); err != nil {
		return nil, err
	}

	if viewportAspect <= 0.5 || viewportAspect > 4.0 {
		viewportAspect = 16.0 / 9.0
	}
	imgAspect := float64(wPx) / float64(hPx)
	normW := 0.28
	normH := normW * viewportAspect / imgAspect
	if normH < 0.04 {
		normH = 0.04
	} else if normH > 0.20 {
		normH = 0.20
	}
	rectStr := fmt.Sprintf("0.020,0.030,%.4f,%.4f", normW, normH)

	var cfg strings.Builder
	cfg.WriteString("overlays = 5\n\n")
	for i := 0; i < 4; i++ {
		cfg.WriteString(fmt.Sprintf("overlay%d_overlay = retrorb-welcome-%d.png\n", i, i))
		cfg.WriteString(fmt.Sprintf("overlay%d_full_screen = true\n", i))
		cfg.WriteString(fmt.Sprintf("overlay%d_normalized = true\n", i))
		cfg.WriteString(fmt.Sprintf("overlay%d_rect = \"%s\"\n", i, rectStr))
		cfg.WriteString(fmt.Sprintf("overlay%d_descs = 0\n\n", i))
	}
	cfg.WriteString("overlay4_overlay = retrorb-welcome-empty.png\n")
	cfg.WriteString("overlay4_full_screen = true\n")
	cfg.WriteString("overlay4_normalized = true\n")
	cfg.WriteString("overlay4_rect = \"0.0,0.0,0.001,0.001\"\n")
	cfg.WriteString("overlay4_descs = 0\n")

	cfgPath := filepath.Join(configDir, "retrorb-welcome.cfg")
	if err := os.WriteFile(cfgPath, []byte(cfg.String()), 0o644); err != nil {
		return nil, err
	}

	port, err := pickFreeLocalUDPPort()
	if err != nil {
		return nil, err
	}

	return &welcomeOverlaySpec{
		ConfigPath: cfgPath,
		UDPPort:    port,
	}, nil
}

func scaleImageAlpha(src image.Image, factor float64) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			if factor < 1.0 && c.A > 0 {
				scaled := float64(c.A) * factor
				if scaled < 0 {
					scaled = 0
				} else if scaled > 255 {
					scaled = 255
				}
				c.A = uint8(scaled + 0.5)
			}
			dst.SetNRGBA(x-b.Min.X, y-b.Min.Y, c)
		}
	}
	return dst
}

func writePNGFile(path string, img image.Image) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if encErr := png.Encode(f, img); encErr != nil {
		_ = f.Close()
		return encErr
	}
	return f.Close()
}

func pickFreeLocalUDPPort() (int, error) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.Port <= 0 {
		return 0, fmt.Errorf("UDP port unavailable")
	}
	return addr.Port, nil
}

// scheduleWelcomeOverlayDismiss waits for RetroArch's UDP Network Command Interface on localhost
// to report active gameplay (GET_STATUS), holds the welcome toast for displayDuration, and then
// dispatches 4 OVERLAY_NEXT packets spaced fadeStepDelay apart to fade into the transparent layer.
func scheduleWelcomeOverlayDismiss(
	port int,
	stopCh <-chan struct{},
	displayDuration time.Duration,
	fadeStepDelay time.Duration,
) {
	if port <= 0 {
		return
	}
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return
	}
	defer conn.Close()

	// Wait up to 20s for RetroArch UDP interface to come online and start playing.
	deadline := time.Now().Add(20 * time.Second)
	buf := make([]byte, 512)
	nonEmptyReplies := 0

	for time.Now().Before(deadline) {
		select {
		case <-stopCh:
			return
		default:
		}

		_, _ = conn.Write([]byte("GET_STATUS\n"))
		_ = conn.SetReadDeadline(time.Now().Add(180 * time.Millisecond))
		n, readErr := conn.Read(buf)
		if readErr == nil && n > 0 {
			reply := strings.ToUpper(strings.TrimSpace(string(buf[:n])))
			if strings.Contains(reply, "PLAYING") || strings.Contains(reply, "PAUSED") {
				break
			}
			nonEmptyReplies++
			if nonEmptyReplies >= 3 {
				break
			}
		}

		select {
		case <-stopCh:
			return
		case <-time.After(150 * time.Millisecond):
		}
	}

	if displayDuration > 0 {
		timer := time.NewTimer(displayDuration)
		select {
		case <-stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	for i := 0; i < 4; i++ {
		select {
		case <-stopCh:
			return
		default:
		}
		_, _ = conn.Write([]byte("OVERLAY_NEXT\n"))
		if i < 3 && fadeStepDelay > 0 {
			timer := time.NewTimer(fadeStepDelay)
			select {
			case <-stopCh:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}
