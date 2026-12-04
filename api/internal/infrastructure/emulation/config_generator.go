package emulation

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"retromancy/api/internal/domain"
)

// ConfigGenerator composes 3-tier RetroArch configurations (Global -> Core -> Game/Version storage overrides).
type ConfigGenerator struct {
	registry *RegistryStore
}

func NewConfigGenerator(registry *RegistryStore) *ConfigGenerator {
	return &ConfigGenerator{registry: registry}
}

// Generate writes retroarch.cfg for a game profile, giving highest precedence to storage isolation
// and savestate_auto_load = "false" safety rules from Section 12.
func (g *ConfigGenerator) Generate(
	profileDir string,
	core domain.CoreVersionInfo,
	prefs domain.RetroArchPreferences,
	coreOptions map[string]string,
) (string, error) {
	savesDir := filepath.Join(profileDir, "saves")
	statesDir := filepath.Join(profileDir, "states")
	configDir := filepath.Join(profileDir, "config")
	for _, d := range []string{savesDir, statesDir, configDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", fmt.Errorf("create profile dir %s: %w", d, err)
		}
	}

	// Level 1: Global user preferences
	kv := map[string]string{
		"video_fullscreen":    boolCfg(prefs.Fullscreen),
		"savestate_auto_save": boolCfg(prefs.SaveStateAutoSave),
		"autosave_interval":   strconv.Itoa(maxInt(prefs.AutosaveInterval, 10)),
	}
	if strings.TrimSpace(prefs.VideoDriver) != "" {
		kv["video_driver"] = strings.TrimSpace(prefs.VideoDriver)
	}
	if strings.TrimSpace(prefs.AudioDriver) != "" {
		kv["audio_driver"] = strings.TrimSpace(prefs.AudioDriver)
	}
	if strings.TrimSpace(prefs.Language) != "" {
		kv["user_language"] = strings.TrimSpace(prefs.Language)
	}

	// Level 2: Core-specific options (written both into config/<coreId>/<coreId>.opt and overrideable)
	if len(coreOptions) > 0 && core.CoreID != "" {
		optDir := filepath.Join(configDir, core.CoreID)
		if err := os.MkdirAll(optDir, 0o755); err == nil {
			_ = writeCoreOptionsFile(filepath.Join(optDir, core.CoreID+".opt"), coreOptions)
		}
	}
	// Route core-managed persistent system/memory-card/NAND storage safely away from shared dirs when appropriate.
	systemDir := g.registry.FirmwareDir()
	kv["system_directory"] = systemDir

	// Level 3 (Highest Precedence): Critical storage isolation & safety directives
	coresRoot := g.registry.CoresDir()
	if strings.TrimSpace(core.InstallDir) != "" {
		coresRoot = core.InstallDir
	}
	kv["savefile_directory"] = savesDir
	kv["savestate_directory"] = statesDir
	kv["libretro_directory"] = coresRoot
	kv["libretro_info_path"] = g.registry.CoreInfoDir()
	kv["assets_directory"] = g.registry.AssetsDir()
	kv["joypad_autoconfig_dir"] = g.registry.AutoconfigDir()
	kv["rgui_config_directory"] = configDir
	kv["core_options_path"] = filepath.Join(configDir, "retroarch-core-options.cfg")
	kv["savefiles_in_content_dir"] = "false"
	kv["savestates_in_content_dir"] = "false"
	kv["sort_savefiles_enable"] = "false"
	kv["sort_savestates_enable"] = "false"
	kv["sort_savefiles_by_content_enable"] = "false"
	kv["sort_savestates_by_content_enable"] = "false"
	kv["savestate_auto_load"] = "false"
	kv["config_save_on_exit"] = "false"

	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteString("# Gerado automaticamente pelo Retrorb — não edite diretórios de save manualmente.\n")
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(" = ")
		b.WriteString(fmtQuoteCfg(kv[k]))
		b.WriteByte('\n')
	}

	cfgPath := filepath.Join(profileDir, "retroarch.cfg")
	if err := os.WriteFile(cfgPath, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("write retroarch.cfg: %w", err)
	}
	return cfgPath, nil
}

func writeCoreOptionsFile(path string, opts map[string]string) error {
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(" = ")
		b.WriteString(fmtQuoteCfg(opts[k]))
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func boolCfg(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func maxInt(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}
