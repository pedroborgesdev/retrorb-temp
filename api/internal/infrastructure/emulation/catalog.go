package emulation

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const (
	defaultLibretroStableURL  = "https://buildbot.libretro.com/stable/"
	defaultLibretroNightlyURL = "https://buildbot.libretro.com/nightly/"
	defaultLibretroAssetsURL  = "https://buildbot.libretro.com/assets/frontend/"
)

var semverDirRe = regexp.MustCompile(`href="([0-9]+\.[0-9]+(?:\.[0-9]+)?)/"`)

// CoreCatalogEntry defines metadata, supported platforms, and firmware definitions for one Libretro core.
type CoreCatalogEntry struct {
	ID                 string
	LibretroName       string // base name on buildbot e.g. "mgba" -> mgba_libretro.so
	DisplayName        string
	Description        string
	Platforms          []string
	Extensions         []string
	SupportsSaves      bool
	SupportsSavestates bool
	Firmware           []domain.FirmwareRequirement
}

// PlatformMapping maps a canonical console name to RetroArch cores or marks it as standalone-only.
type PlatformMapping struct {
	Platform        string
	Engine          string // "retroarch" | "standalone"
	PreferredCoreID string
	AlternativeIDs  []string
	Note            string
}

// CoreCatalog combines built-in compatibility tables, Libretro .info files, and Buildbot remote feeds.
type CoreCatalog struct {
	httpClient     ports.HTTPDoer
	stableBaseURL  string
	nightlyBaseURL string
	assetsBaseURL  string
	mu             sync.RWMutex
	cores          map[string]CoreCatalogEntry
	order          []string
	mappings       map[string]PlatformMapping
	firmware       map[string]domain.FirmwareRequirement
}

// NewCoreCatalog creates a CoreCatalog backed by curated compatibility mappings and Buildbot feeds.
func NewCoreCatalog(client ports.HTTPDoer) *CoreCatalog {
	if client == nil {
		client = http.DefaultClient
	}
	c := &CoreCatalog{
		httpClient:     client,
		stableBaseURL:  defaultLibretroStableURL,
		nightlyBaseURL: defaultLibretroNightlyURL,
		assetsBaseURL:  defaultLibretroAssetsURL,
		cores:          make(map[string]CoreCatalogEntry),
		mappings:       make(map[string]PlatformMapping),
		firmware:       make(map[string]domain.FirmwareRequirement),
	}
	c.seedDefaults()
	return c
}

// WithBaseURLs overrides remote Libretro endpoints (used in tests and offline mirrors).
func (c *CoreCatalog) WithBaseURLs(stableBase, nightlyBase, assetsBase string) *CoreCatalog {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.TrimSpace(stableBase) != "" {
		c.stableBaseURL = strings.TrimRight(stableBase, "/") + "/"
	}
	if strings.TrimSpace(nightlyBase) != "" {
		c.nightlyBaseURL = strings.TrimRight(nightlyBase, "/") + "/"
	}
	if strings.TrimSpace(assetsBase) != "" {
		c.assetsBaseURL = strings.TrimRight(assetsBase, "/") + "/"
	}
	return c
}

func (c *CoreCatalog) seedDefaults() {
	fwDefs := []domain.FirmwareRequirement{
		{ID: "gba_bios.bin", Filename: "gba_bios.bin", Description: "BIOS oficial opcional do Game Boy Advance para intros e compatibilidade estrita.", Required: false, CoreIDs: []string{"mgba", "vbam"}},
		{ID: "bios7.bin", Filename: "bios7.bin", Description: "BIOS ARM7 do Nintendo DS (necessária para inicialização direta via firmware/DSi).", Required: false, CoreIDs: []string{"melondsds", "desmume"}},
		{ID: "bios9.bin", Filename: "bios9.bin", Description: "BIOS ARM9 do Nintendo DS.", Required: false, CoreIDs: []string{"melondsds", "desmume"}},
		{ID: "firmware.bin", Filename: "firmware.bin", Description: "Imagem de firmware do Nintendo DS.", Required: false, CoreIDs: []string{"melondsds", "desmume"}},
		{ID: "scph5501.bin", Filename: "scph5501.bin", Description: "BIOS PlayStation (NTSC-U). Obrigatória para Beetle PSX HW.", Required: true, CoreIDs: []string{"mednafen_psx_hw", "pcsx_rearmed"}},
		{ID: "scph5500.bin", Filename: "scph5500.bin", Description: "BIOS PlayStation (NTSC-J) opcional para títulos japoneses.", Required: false, CoreIDs: []string{"mednafen_psx_hw", "pcsx_rearmed"}},
		{ID: "scph5502.bin", Filename: "scph5502.bin", Description: "BIOS PlayStation (PAL) opcional para títulos europeus.", Required: false, CoreIDs: []string{"mednafen_psx_hw", "pcsx_rearmed"}},
		{ID: "dc_boot.bin", Filename: "dc_boot.bin", Description: "BIOS do Sega Dreamcast (opcional na maioria dos jogos com HLE).", Required: false, CoreIDs: []string{"flycast"}},
		{ID: "bios_CD_U.bin", Filename: "bios_CD_U.bin", Description: "BIOS Sega CD / Mega-CD (EUA). Obrigatória para jogos de Sega CD.", Required: true, CoreIDs: []string{"genesis_plus_gx", "picodrive"}},
		{ID: "saturn_bios.bin", Filename: "saturn_bios.bin", Description: "BIOS Sega Saturn para compatibilidade máxima.", Required: false, CoreIDs: []string{"mednafen_saturn"}},
		{ID: "disksys.rom", Filename: "disksys.rom", Description: "BIOS do Famicom Disk System.", Required: true, CoreIDs: []string{"mesen", "nestopia"}},
		{ID: "neogeo.zip", Filename: "neogeo.zip", Description: "Conjunto de BIOS Neo Geo AES/MVS obrigatório para jogos arcade/Neo Geo.", Required: true, CoreIDs: []string{"fbneo"}},
		{ID: "panafz10.bin", Filename: "panafz10.bin", Description: "BIOS Panasonic FZ-10 obrigatória para 3DO.", Required: true, CoreIDs: []string{"opera"}},
		{ID: "syscard3.pce", Filename: "syscard3.pce", Description: "System Card 3 necessário para jogos TurboGrafx-CD / PC Engine CD.", Required: true, CoreIDs: []string{"mednafen_pce"}},
	}
	for _, fw := range fwDefs {
		c.firmware[fw.Filename] = fw
	}

	entries := []CoreCatalogEntry{
		{
			ID: "gambatte", LibretroName: "gambatte", DisplayName: "Gambatte",
			Description: "Emulador preciso e leve de Game Boy e Game Boy Color.",
			Platforms:   []string{"Game Boy", "Game Boy Color"}, Extensions: []string{"gb", "gbc", "dmg"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "sameboy", LibretroName: "sameboy", DisplayName: "SameBoy",
			Description: "Alternativa de altíssima precisão para Game Boy e Game Boy Color.",
			Platforms:   []string{"Game Boy", "Game Boy Color"}, Extensions: []string{"gb", "gbc", "sgb"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mgba", LibretroName: "mgba", DisplayName: "mGBA",
			Description: "Core de referência para Game Boy Advance, com suporte também a GB e GBC.",
			Platforms:   []string{"Game Boy Advance", "Game Boy", "Game Boy Color"}, Extensions: []string{"gba", "gb", "gbc"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "vbam", LibretroName: "vbam", DisplayName: "VBA-M",
			Description: "Alternativa madura para Game Boy Advance com recursos extras de link.",
			Platforms:   []string{"Game Boy Advance", "Game Boy", "Game Boy Color"}, Extensions: []string{"gba", "gb", "gbc"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "melondsds", LibretroName: "melondsds", DisplayName: "melonDS DS",
			Description: "Core moderno e preciso para Nintendo DS e DSi com suporte a toque e tela dupla.",
			Platforms:   []string{"Nintendo DS"}, Extensions: []string{"nds", "dsi"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "desmume", LibretroName: "desmume", DisplayName: "DeSmuME",
			Description: "Core clássico de Nintendo DS com amplo histórico de compatibilidade.",
			Platforms:   []string{"Nintendo DS"}, Extensions: []string{"nds"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "azahar", LibretroName: "azahar", DisplayName: "Azahar",
			Description: "Core moderno para Nintendo 3DS focado em desempenho e precisão gráfica.",
			Platforms:   []string{"Nintendo 3DS"}, Extensions: []string{"3ds", "cci", "cxi"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "citra", LibretroName: "citra", DisplayName: "Citra",
			Description: "Core alternativo legado para jogos de Nintendo 3DS.",
			Platforms:   []string{"Nintendo 3DS"}, Extensions: []string{"3ds", "cci", "cia"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mesen", LibretroName: "mesen", DisplayName: "Mesen",
			Description: "Emulador de altíssima precisão para NES e Famicom Disk System.",
			Platforms:   []string{"Nintendo Entertainment System", "Nintendo Famicom Disk System"}, Extensions: []string{"nes", "fds", "unf"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "nestopia", LibretroName: "nestopia", DisplayName: "Nestopia UE",
			Description: "Core leve e altamente compatível com a biblioteca clássica de NES.",
			Platforms:   []string{"Nintendo Entertainment System", "Nintendo Famicom Disk System"}, Extensions: []string{"nes", "fds"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "snes9x", LibretroName: "snes9x", DisplayName: "Snes9x",
			Description: "Emulador equilibrado de Super Nintendo, rápido e amplamente compatível.",
			Platforms:   []string{"Super Nintendo Entertainment System"}, Extensions: []string{"sfc", "smc", "fig"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "bsnes", LibretroName: "bsnes", DisplayName: "bsnes",
			Description: "Core de altíssima fidelidade para Super Nintendo / Super Famicom.",
			Platforms:   []string{"Super Nintendo Entertainment System"}, Extensions: []string{"sfc", "smc"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mupen64plus_next", LibretroName: "mupen64plus_next", DisplayName: "Mupen64Plus-Next",
			Description: "Core principal de Nintendo 64 com RDP moderno (GLideN64/ParaLLEl).",
			Platforms:   []string{"Nintendo 64"}, Extensions: []string{"z64", "n64", "v64"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "parallel_n64", LibretroName: "parallel_n64", DisplayName: "ParaLLEl N64",
			Description: "Alternativa para Nintendo 64 com suporte a rasterização por software/Vulkan.",
			Platforms:   []string{"Nintendo 64"}, Extensions: []string{"z64", "n64", "v64"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mednafen_psx_hw", LibretroName: "mednafen_psx_hw", DisplayName: "Beetle PSX HW",
			Description: "Core de PlayStation 1 acelerado por hardware (Vulkan/OpenGL) com alta fidelidade.",
			Platforms:   []string{"PlayStation"}, Extensions: []string{"cue", "chd", "pbp", "m3u", "iso"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "pcsx_rearmed", LibretroName: "pcsx_rearmed", DisplayName: "PCSX ReARMed",
			Description: "Core leve para PlayStation 1 com HLE BIOS integrada quando necessário.",
			Platforms:   []string{"PlayStation"}, Extensions: []string{"cue", "chd", "pbp", "bin", "iso"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "pcsx2", LibretroName: "pcsx2", DisplayName: "LRPS2 (PCSX2)",
			Description: "Core de PlayStation 2 baseado no PCSX2 para execução de jogos em disco.",
			Platforms:   []string{"PlayStation 2"}, Extensions: []string{"iso", "chd", "cso", "bin"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "play", LibretroName: "play", DisplayName: "Play!",
			Description: "Emulador experimental alternativo de PlayStation 2 sem exigência de BIOS.",
			Platforms:   []string{"PlayStation 2"}, Extensions: []string{"iso", "cso", "chd"},
			SupportsSaves: true, SupportsSavestates: false,
		},
		{
			ID: "ppsspp", LibretroName: "ppsspp", DisplayName: "PPSSPP",
			Description: "Core oficial de PlayStation Portable com upscaling em alta definição.",
			Platforms:   []string{"PlayStation Portable"}, Extensions: []string{"iso", "cso", "pbp"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "genesis_plus_gx", LibretroName: "genesis_plus_gx", DisplayName: "Genesis Plus GX",
			Description: "Core de referência para Mega Drive, Master System, Game Gear e Sega CD.",
			Platforms:   []string{"Sega Genesis / Mega Drive", "Sega Master System", "Sega Game Gear", "Sega CD"}, Extensions: []string{"md", "gen", "bin", "sms", "gg", "cue", "chd"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "picodrive", LibretroName: "picodrive", DisplayName: "PicoDrive",
			Description: "Core rápido para Mega Drive, Sega CD e único recomendado para Sega 32X.",
			Platforms:   []string{"Sega Genesis / Mega Drive", "Sega 32X", "Sega CD", "Sega Master System"}, Extensions: []string{"md", "32x", "gen", "bin", "cue", "chd"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "flycast", LibretroName: "flycast", DisplayName: "Flycast",
			Description: "Core moderno de Sega Dreamcast e placas arcade Naomi/Atomiswave.",
			Platforms:   []string{"Sega Dreamcast", "Sega Naomi"}, Extensions: []string{"chd", "cdi", "gdi", "cue"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "dolphin", LibretroName: "dolphin", DisplayName: "Dolphin",
			Description: "Core oficial de GameCube e Nintendo Wii no Libretro.",
			Platforms:   []string{"Nintendo GameCube", "Nintendo Wii"}, Extensions: []string{"rvz", "iso", "gcm", "wbfs", "ciso"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mednafen_saturn", LibretroName: "mednafen_saturn", DisplayName: "Beetle Saturn",
			Description: "Emulador preciso para biblioteca do Sega Saturn.",
			Platforms:   []string{"Sega Saturn"}, Extensions: []string{"cue", "chd", "ccd", "m3u"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "stella", LibretroName: "stella", DisplayName: "Stella",
			Description: "Emulador padrão e altamente compatível para Atari 2600.",
			Platforms:   []string{"Atari 2600"}, Extensions: []string{"a26", "bin"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "prosystem", LibretroName: "prosystem", DisplayName: "ProSystem",
			Description: "Core dedicado para Atari 7800.",
			Platforms:   []string{"Atari 7800"}, Extensions: []string{"a78", "bin"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "handy", LibretroName: "handy", DisplayName: "Handy",
			Description: "Core leve para Atari Lynx.",
			Platforms:   []string{"Atari Lynx"}, Extensions: []string{"lnx", "lyx"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "fbneo", LibretroName: "fbneo", DisplayName: "FinalBurn Neo",
			Description: "Core arcade de referência para Neo Geo, CPS-1/2/3 e MAME moderno.",
			Platforms:   []string{"Neo Geo", "Neo Geo AES", "Neo Geo CD", "Capcom Play System 1", "Capcom Play System 2", "Capcom Play System 3", "MAME"}, Extensions: []string{"zip", "7z"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mednafen_pce", LibretroName: "mednafen_pce", DisplayName: "Beetle PCE",
			Description: "Core preciso de PC Engine / TurboGrafx-16, SuperGrafx e CD.",
			Platforms:   []string{"TurboGrafx-16 / PC Engine", "TurboGrafx-CD / PC Engine CD", "Super Grafx"}, Extensions: []string{"pce", "sgx", "cue", "chd"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "mednafen_wswan", LibretroName: "mednafen_wswan", DisplayName: "Beetle WonderSwan",
			Description: "Core para WonderSwan e WonderSwan Color.",
			Platforms:   []string{"WonderSwan", "WonderSwan Color"}, Extensions: []string{"ws", "wsc"},
			SupportsSaves: true, SupportsSavestates: true,
		},
		{
			ID: "opera", LibretroName: "opera", DisplayName: "Opera",
			Description: "Core para consoles 3DO Interactive Multiplayer.",
			Platforms:   []string{"3DO"}, Extensions: []string{"iso", "cue", "chd"},
			SupportsSaves: true, SupportsSavestates: true,
		},
	}

	for _, entry := range entries {
		for _, fw := range fwDefs {
			for _, cid := range fw.CoreIDs {
				if cid == entry.ID {
					entry.Firmware = append(entry.Firmware, fw)
				}
			}
		}
		c.cores[entry.ID] = entry
		c.order = append(c.order, entry.ID)
	}

	retroMappings := []PlatformMapping{
		{Platform: "Game Boy", Engine: "retroarch", PreferredCoreID: "gambatte", AlternativeIDs: []string{"sameboy", "mgba"}},
		{Platform: "Game Boy Color", Engine: "retroarch", PreferredCoreID: "gambatte", AlternativeIDs: []string{"sameboy", "mgba"}},
		{Platform: "Game Boy Advance", Engine: "retroarch", PreferredCoreID: "mgba", AlternativeIDs: []string{"vbam"}},
		{Platform: "Nintendo DS", Engine: "retroarch", PreferredCoreID: "melondsds", AlternativeIDs: []string{"desmume"}},
		{Platform: "Nintendo 3DS", Engine: "retroarch", PreferredCoreID: "azahar", AlternativeIDs: []string{"citra"}},
		{Platform: "Nintendo Entertainment System", Engine: "retroarch", PreferredCoreID: "mesen", AlternativeIDs: []string{"nestopia"}},
		{Platform: "Nintendo Famicom Disk System", Engine: "retroarch", PreferredCoreID: "mesen", AlternativeIDs: []string{"nestopia"}},
		{Platform: "Super Nintendo Entertainment System", Engine: "retroarch", PreferredCoreID: "snes9x", AlternativeIDs: []string{"bsnes"}},
		{Platform: "Nintendo 64", Engine: "retroarch", PreferredCoreID: "mupen64plus_next", AlternativeIDs: []string{"parallel_n64"}},
		{Platform: "PlayStation", Engine: "retroarch", PreferredCoreID: "mednafen_psx_hw", AlternativeIDs: []string{"pcsx_rearmed"}},
		{Platform: "PlayStation 2", Engine: "retroarch", PreferredCoreID: "pcsx2", AlternativeIDs: []string{"play"}},
		{Platform: "PlayStation Portable", Engine: "retroarch", PreferredCoreID: "ppsspp"},
		{Platform: "Sega Genesis / Mega Drive", Engine: "retroarch", PreferredCoreID: "genesis_plus_gx", AlternativeIDs: []string{"picodrive"}},
		{Platform: "Sega Master System", Engine: "retroarch", PreferredCoreID: "genesis_plus_gx", AlternativeIDs: []string{"picodrive"}},
		{Platform: "Sega Game Gear", Engine: "retroarch", PreferredCoreID: "genesis_plus_gx"},
		{Platform: "Sega CD", Engine: "retroarch", PreferredCoreID: "genesis_plus_gx", AlternativeIDs: []string{"picodrive"}},
		{Platform: "Sega 32X", Engine: "retroarch", PreferredCoreID: "picodrive"},
		{Platform: "Sega Dreamcast", Engine: "retroarch", PreferredCoreID: "flycast"},
		{Platform: "Sega Naomi", Engine: "retroarch", PreferredCoreID: "flycast"},
		{Platform: "Nintendo GameCube", Engine: "retroarch", PreferredCoreID: "dolphin"},
		{Platform: "Nintendo Wii", Engine: "retroarch", PreferredCoreID: "dolphin"},
		{Platform: "Sega Saturn", Engine: "retroarch", PreferredCoreID: "mednafen_saturn"},
		{Platform: "Atari 2600", Engine: "retroarch", PreferredCoreID: "stella"},
		{Platform: "Atari 7800", Engine: "retroarch", PreferredCoreID: "prosystem"},
		{Platform: "Atari Lynx", Engine: "retroarch", PreferredCoreID: "handy"},
		{Platform: "Neo Geo", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "Neo Geo AES", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "Neo Geo CD", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "Capcom Play System 1", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "Capcom Play System 2", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "Capcom Play System 3", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "MAME", Engine: "retroarch", PreferredCoreID: "fbneo"},
		{Platform: "TurboGrafx-16 / PC Engine", Engine: "retroarch", PreferredCoreID: "mednafen_pce"},
		{Platform: "TurboGrafx-CD / PC Engine CD", Engine: "retroarch", PreferredCoreID: "mednafen_pce"},
		{Platform: "Super Grafx", Engine: "retroarch", PreferredCoreID: "mednafen_pce"},
		{Platform: "WonderSwan", Engine: "retroarch", PreferredCoreID: "mednafen_wswan"},
		{Platform: "WonderSwan Color", Engine: "retroarch", PreferredCoreID: "mednafen_wswan"},
		{Platform: "3DO", Engine: "retroarch", PreferredCoreID: "opera"},
	}
	for _, m := range retroMappings {
		c.mappings[normalizePlatformKey(m.Platform)] = m
	}

	standalone := []struct {
		platform string
		note     string
	}{
		{"Xbox 360", "Xbox 360 requer integração com emulador standalone (ex.: Xenia), fora do escopo do RetroArch nesta versão."},
		{"PlayStation 3", "PlayStation 3 requer emulador standalone (ex.: RPCS3), não atendido pelo RetroArch."},
		{"PlayStation 4", "PlayStation 4 requer emulador standalone dedicado."},
		{"PlayStation Vita", "PlayStation Vita requer emulador standalone (ex.: Vita3K)."},
		{"Nintendo Wii U", "Nintendo Wii U requer emulador standalone (ex.: Cemu) nesta versão."},
		{"Xbox", "Xbox clássico requer emulador standalone (ex.: xemu)."},
	}
	for _, st := range standalone {
		c.mappings[normalizePlatformKey(st.platform)] = PlatformMapping{
			Platform: st.platform,
			Engine:   "standalone",
			Note:     st.note,
		}
	}
}

func normalizePlatformKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func (c *CoreCatalog) AllCores() []CoreCatalogEntry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]CoreCatalogEntry, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.cores[id])
	}
	return out
}

func (c *CoreCatalog) GetCore(coreID string) (CoreCatalogEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.cores[strings.TrimSpace(coreID)]
	return entry, ok
}

func (c *CoreCatalog) AllFirmware() []domain.FirmwareRequirement {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]domain.FirmwareRequirement, 0, len(c.firmware))
	for _, fw := range c.firmware {
		out = append(out, fw)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Required != out[j].Required {
			return out[i].Required
		}
		return out[i].Filename < out[j].Filename
	})
	return out
}

func (c *CoreCatalog) ResolvePlatform(platform string) (PlatformMapping, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	key := normalizePlatformKey(platform)
	if m, ok := c.mappings[key]; ok {
		return m, true
	}
	// Friendly aliases if legacy manifests use short platform labels.
	aliases := map[string]string{
		"gba":           "game boy advance",
		"gbc":           "game boy color",
		"gb":            "game boy",
		"nds":           "nintendo ds",
		"ds":            "nintendo ds",
		"3ds":           "nintendo 3ds",
		"nes":           "nintendo entertainment system",
		"snes":          "super nintendo entertainment system",
		"n64":           "nintendo 64",
		"ps1":           "playstation",
		"psx":           "playstation",
		"ps2":           "playstation 2",
		"ps3":           "playstation 3",
		"psp":           "playstation portable",
		"mega drive":    "sega genesis / mega drive",
		"genesis":       "sega genesis / mega drive",
		"dreamcast":     "sega dreamcast",
		"gamecube":      "nintendo gamecube",
		"wii":           "nintendo wii",
		"master system": "sega master system",
	}
	if canonical, ok := aliases[key]; ok {
		m, exists := c.mappings[canonical]
		return m, exists
	}
	return PlatformMapping{}, false
}

func (c *CoreCatalog) CompatibleCoresForPlatform(platform string) []CoreCatalogEntry {
	mapping, ok := c.ResolvePlatform(platform)
	if ok && mapping.Engine == "retroarch" {
		ids := append([]string{mapping.PreferredCoreID}, mapping.AlternativeIDs...)
		seen := make(map[string]struct{})
		out := make([]CoreCatalogEntry, 0, len(ids))
		for _, id := range ids {
			if _, dup := seen[id]; dup || id == "" {
				continue
			}
			seen[id] = struct{}{}
			if entry, exists := c.GetCore(id); exists {
				out = append(out, entry)
			}
		}
		return out
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	key := normalizePlatformKey(platform)
	var out []CoreCatalogEntry
	for _, id := range c.order {
		entry := c.cores[id]
		for _, p := range entry.Platforms {
			if normalizePlatformKey(p) == key {
				out = append(out, entry)
				break
			}
		}
	}
	return out
}

// EnrichFromInfoDir parses installed Libretro .info files under coreInfoDir to update extensions, save/state flags, and names.
func (c *CoreCatalog) EnrichFromInfoDir(coreInfoDir string) {
	entries, err := os.ReadDir(coreInfoDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), "_libretro.info") {
			continue
		}
		coreID := strings.TrimSuffix(entry.Name(), "_libretro.info")
		parsed := parseInfoFile(filepath.Join(coreInfoDir, entry.Name()))
		if len(parsed) == 0 {
			continue
		}
		c.mu.Lock()
		existing, ok := c.cores[coreID]
		if ok {
			if name := parsed["display_name"]; name != "" {
				existing.DisplayName = name
			}
			if exts := parsed["supported_extensions"]; exts != "" {
				existing.Extensions = splitPipe(exts)
			}
			if val, has := parsed["savestate"]; has {
				existing.SupportsSavestates = val != "false" && val != "0"
			}
			c.cores[coreID] = existing
		}
		c.mu.Unlock()
	}
}

func parseInfoFile(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	out := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		val = strings.Trim(val, `"`)
		out[key] = val
	}
	return out
}

func splitPipe(raw string) []string {
	parts := strings.Split(raw, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// FetchRemoteRuntimes queries Libretro's stable directory index and builds available runtime versions for env.
func (c *CoreCatalog) FetchRemoteRuntimes(ctx context.Context, env domain.EmulationEnvironment) ([]domain.RuntimeVersionInfo, error) {
	if !env.Supported {
		return nil, domain.BadRequest(env.UnsupportedNote)
	}
	c.mu.RLock()
	stableBase := c.stableBaseURL
	c.mu.RUnlock()

	body, err := c.fetchText(ctx, stableBase)
	if err != nil {
		return nil, err
	}

	matches := semverDirRe.FindAllStringSubmatch(body, -1)
	seen := make(map[string]struct{})
	versions := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		ver := m[1]
		if _, dup := seen[ver]; dup {
			continue
		}
		seen[ver] = struct{}{}
		versions = append(versions, ver)
	}
	sort.Slice(versions, func(i, j int) bool {
		return compareSemver(versions[i], versions[j]) > 0
	})
	if len(versions) > 15 {
		versions = versions[:15]
	}

	out := make([]domain.RuntimeVersionInfo, 0, len(versions))
	for _, ver := range versions {
		downloadURL := fmt.Sprintf("%s%s/%s/%s/%s", stableBase, ver, env.LibretroOS, env.LibretroArch, env.RuntimeArtifact)
		out = append(out, domain.RuntimeVersionInfo{
			Version:     ver,
			BuildID:     "stable",
			InstallKey:  makeInstallKey(ver, "stable"),
			Channel:     "stable",
			Available:   true,
			DownloadURL: downloadURL,
			OS:          env.OS,
			Arch:        env.Arch,
		})
	}
	return out, nil
}

// FetchRemoteCores queries Libretro Buildbot's .index-extended file for available core artifacts and CRC32/build IDs.
func (c *CoreCatalog) FetchRemoteCores(ctx context.Context, env domain.EmulationEnvironment) ([]domain.CoreVersionInfo, error) {
	if !env.Supported {
		return nil, domain.BadRequest(env.UnsupportedNote)
	}
	c.mu.RLock()
	nightlyBase := c.nightlyBaseURL
	c.mu.RUnlock()

	baseDirURL := fmt.Sprintf("%s%s/%s/latest/", nightlyBase, env.LibretroOS, env.LibretroArch)
	indexText, err := c.fetchText(ctx, baseDirURL+".index-extended")
	if err != nil {
		return nil, err
	}

	suffix := "_libretro" + env.CoreExtension + ".zip"
	var out []domain.CoreVersionInfo
	scanner := bufio.NewScanner(strings.NewReader(indexText))
	for scanner.Scan() {
		fields := strings.Fields(strings.TrimSpace(scanner.Text()))
		if len(fields) < 3 {
			continue
		}
		releaseDate := fields[0]
		crc32Hex := strings.ToLower(fields[1])
		filename := fields[2]
		if !strings.HasSuffix(filename, suffix) {
			continue
		}
		coreID := strings.TrimSuffix(filename, suffix)
		shortCRC := crc32Hex
		if len(shortCRC) > 8 {
			shortCRC = shortCRC[:8]
		}
		buildID := releaseDate
		if shortCRC != "" {
			buildID = releaseDate + "-" + shortCRC
		}
		out = append(out, domain.CoreVersionInfo{
			CoreID:      coreID,
			Version:     releaseDate,
			BuildID:     shortCRC,
			InstallKey:  makeInstallKey(releaseDate, shortCRC),
			Channel:     "nightly",
			Available:   true,
			DownloadURL: baseDirURL + filename,
			CRC32:       crc32Hex,
			ReleaseDate: releaseDate,
			OS:          env.OS,
			Arch:        env.Arch,
			Note:        buildID,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("nenhum core encontrado no índice do Libretro (%s)", baseDirURL)
	}
	return out, nil
}

func (c *CoreCatalog) AssetsBundleURL(kind string) string {
	c.mu.RLock()
	base := c.assetsBaseURL
	c.mu.RUnlock()
	switch kind {
	case "core-info":
		return base + "info.zip"
	case "assets":
		return base + "assets.zip"
	case "autoconfig":
		return base + "autoconfig.zip"
	default:
		return ""
	}
}

func (c *CoreCatalog) fetchText(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d ao consultar %s", resp.StatusCode, rawURL)
	}
	limited := io.LimitReader(resp.Body, 8*1024*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func compareSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}
