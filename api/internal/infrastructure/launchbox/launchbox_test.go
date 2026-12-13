package launchbox

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/similarity"
	"retrorb/api/internal/ports"
)

func buildTestLaunchBoxDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "Metadata.zip")

	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("Metadata.xml")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}

	const sampleXML = `<?xml version="1.0" standalone="yes"?>
<LaunchBox>
  <Platform>
    <Name>Nintendo 64</Name>
    <Category>Console</Category>
  </Platform>
  <PlatformAlternateName>
    <Name>Nintendo 64</Name>
    <Alternate>N64</Alternate>
  </PlatformAlternateName>
  <Platform>
    <Name>Nintendo Entertainment System</Name>
    <Category>Console</Category>
  </Platform>
  <Platform>
    <Name>Commodore Amiga</Name>
    <Category>Computer</Category>
  </Platform>
  <Game>
    <DatabaseID>101</DatabaseID>
    <Name>Super Mario 64</Name>
    <Platform>Nintendo 64</Platform>
    <Overview>Classic 3D platformer starring Mario.</Overview>
    <ReleaseDate>1996-09-29T00:00:00+00:00</ReleaseDate>
    <ReleaseType>Released</ReleaseType>
    <Developer>Nintendo EAD</Developer>
    <Publisher>Nintendo</Publisher>
    <Genres>Platform; Action</Genres>
    <ESRB>E - Everyone</ESRB>
    <CommunityRating>4.73</CommunityRating>
    <CommunityRatingCount>320</CommunityRatingCount>
    <MaxPlayers>1</MaxPlayers>
    <Cooperative>false</Cooperative>
  </Game>
  <GameAlternateName>
    <DatabaseID>101</DatabaseID>
    <AlternateName>Super Mario 64 Shindou Edition</AlternateName>
    <Region>Japan</Region>
  </GameAlternateName>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Box - Front/Super Mario 64-02.jpg</FileName>
    <Type>Box - Front</Type>
    <Region>Europe</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Box - Front/Super Mario 64-01.jpg</FileName>
    <Type>Box - Front</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Box - 3D/sm64-3d-fr.png</FileName>
    <Type>Box - 3D</Type>
    <Region>France</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Box - 3D/sm64-3d-na.png</FileName>
    <Type>Box - 3D</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Screenshot - Gameplay/sm64-shot.png</FileName>
    <Type>Screenshot - Gameplay</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Screenshot - Game Title/sm64-title.png</FileName>
    <Type>Screenshot - Game Title</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Banner/sm64-banner-jp.png</FileName>
    <Type>Banner</Type>
    <Region>Japan</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Banner/sm64-banner-na.png</FileName>
    <Type>Banner</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Fanart - Background/bg-01.jpg</FileName>
    <Type>Fanart - Background</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Fanart - Background/bg-02.jpg</FileName>
    <Type>Fanart - Background</Type>
    <Region>North America</Region>
  </GameImage>
  <GameImage>
    <DatabaseID>101</DatabaseID>
    <FileName>Nintendo 64/Clear Logo/sm64-logo.png</FileName>
    <Type>Clear Logo</Type>
    <Region>North America</Region>
  </GameImage>
  <Game>
    <DatabaseID>102</DatabaseID>
    <Name>Wave Race 64</Name>
    <Platform>Nintendo 64</Platform>
    <ReleaseYear>1996</ReleaseYear>
    <ReleaseType>Released</ReleaseType>
    <Developer>Nintendo EAD</Developer>
  </Game>
  <Game>
    <DatabaseID>201</DatabaseID>
    <Name>Super Mario Bros. 3</Name>
    <Platform>Nintendo Entertainment System</Platform>
    <Overview>Third NES Mario game.</Overview>
    <ReleaseYear>1988</ReleaseYear>
    <ReleaseType>Released</ReleaseType>
    <CommunityRating>4.9</CommunityRating>
    <CommunityRatingCount>500</CommunityRatingCount>
  </Game>
  <Game>
    <DatabaseID>301</DatabaseID>
    <Name>Shadow of the Beast</Name>
    <Platform>Commodore Amiga</Platform>
    <ReleaseYear>1989</ReleaseYear>
    <ReleaseType>Released</ReleaseType>
  </Game>
</LaunchBox>`

	if _, err := w.Write([]byte(sampleXML)); err != nil {
		t.Fatalf("write xml: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	imp := NewImporter(dir)
	if _, err := imp.Refresh(context.Background(), false); err != nil {
		t.Fatalf("importer refresh: %v", err)
	}
	return dir
}

func TestEnricher_MissingDBDegradesGracefully(t *testing.T) {
	emptyDir := filepath.Join(t.TempDir(), "missing")
	enricher := NewEnricher(emptyDir, nil, nil)
	defer enricher.Close()

	if enricher.IsReady() {
		t.Fatalf("expected IsReady() == false when DB is missing")
	}

	plat := "Nintendo 64"
	icon := "https://romsfun.com/mario.jpg"
	groups := []domain.GroupedGame{{
		ID:             "g1",
		Title:          "Super Mario 64",
		CanonicalQuery: "super mario 64",
		Platform:       &plat,
		Icon:           &icon,
		MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
	}}
	out := enricher.EnrichGroupedGames(context.Background(), groups)
	if out[0].MetadataSource.Provider != "none" || out[0].MetadataSource.Policy != similarity.MetadataPolicyNone || *out[0].Icon != icon {
		t.Fatalf("expected passthrough unchanged when LaunchBox is absent, got %+v", out[0])
	}
}

func TestImporterRefreshReportsExtractionAndImportProgress(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	importer := NewImporter(dir)
	var stages []string
	_, err := importer.RefreshWithProgress(context.Background(), false, func(progress ImportProgress) {
		stages = append(stages, progress.Stage)
	})
	if err != nil {
		t.Fatalf("refresh with progress: %v", err)
	}
	seen := map[string]bool{}
	for _, stage := range stages {
		seen[stage] = true
	}
	if !seen["extract"] || !seen["import"] {
		t.Fatalf("expected extract and import progress stages, got %v", stages)
	}
}

func TestEnricher_GroupedMatchingOverridesAndFallbacks(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	catRepo := catalog.NewFileRepository(filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json"))
	enricher := NewEnricher(dir, catRepo, nil)
	defer enricher.Close()

	if !enricher.IsReady() {
		t.Fatalf("expected LaunchBox Enricher to be ready")
	}

	platN64 := "N64" // Alternate name in platforms/correlative_names
	platNES := "Nintendo Entertainment System"
	platAmiga := "Amiga 500" // Curated alias -> Commodore Amiga
	provIcon := "https://provider.example/mario.jpg"
	waveIcon := "https://provider.example/wave.jpg"
	smb1Icon := "https://provider.example/smb1.jpg"
	size := "8 MB"
	dlCount := 4200

	groups := []domain.GroupedGame{
		{
			ID:             "g-sm64",
			Title:          "Super Mario 64 (USA)",
			CanonicalQuery: "super mario 64",
			Platform:       &platN64,
			Icon:           &provIcon,
			Size:           &size,
			Downloads:      &dlCount,
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
			Variants:       []domain.GroupedVariant{{OriginalTitle: "Super Mario 64 (USA)", Provider: "romsfun", ProviderLabel: "RomsFun"}},
		},
		{
			ID:             "g-wave",
			Title:          "Wave Race 64 (USA)",
			CanonicalQuery: "wave race 64",
			Platform:       &platN64,
			Icon:           &waveIcon, // Wave Race has NO image in LaunchBox test fixture -> must keep Icon
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
		},
		{
			ID:             "g-smb1",
			Title:          "Super Mario Bros.",
			CanonicalQuery: "super mario bros",
			Platform:       &platNES, // Only SMB 3 is in DB -> sequence mismatch must prevent overriding SMB1 with SMB3
			Icon:           &smb1Icon,
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
		},
		{
			ID:             "g-amiga",
			Title:          "Shadow of the Beast (Europe)",
			CanonicalQuery: "shadow of the beast",
			Platform:       &platAmiga,
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
		},
	}

	out := enricher.EnrichGroupedGames(context.Background(), groups)

	// 1. SM64: full override + Box Front NA preferred + Downloads/Size/Variants preserved
	if out[0].Title != "Super Mario 64" {
		t.Fatalf("expected LaunchBox title, got %q", out[0].Title)
	}
	wantCover := BuildImageURL("Nintendo 64/Box - Front/Super Mario 64-01.jpg")
	if out[0].Icon == nil || *out[0].Icon != wantCover {
		t.Fatalf("expected North America Box - Front %q, got %v", wantCover, out[0].Icon)
	}
	if out[0].StarsRate == nil || *out[0].StarsRate != 4.7 {
		t.Fatalf("expected rounded StarsRate 4.7, got %v", out[0].StarsRate)
	}
	if out[0].LaunchBoxID == nil || *out[0].LaunchBoxID != 101 {
		t.Fatalf("expected LaunchBoxID 101, got %v", out[0].LaunchBoxID)
	}
	if out[0].MetadataSource.Provider != "launchbox" || out[0].MetadataSource.Policy != similarity.MetadataPolicyLaunchBox {
		t.Fatalf("expected LaunchBox MetadataSource, got %+v", out[0].MetadataSource)
	}
	if out[0].Size == nil || *out[0].Size != "8 MB" || out[0].Downloads == nil || *out[0].Downloads != 4200 || len(out[0].Variants) != 1 {
		t.Fatalf("provider download/variant fields should be preserved: %+v", out[0])
	}

	// 2. Wave Race 64: matched in LB (ReleaseDate fallback 1996, Developer), but keeps provider icon since LB has none
	if out[1].LaunchBoxID == nil || *out[1].LaunchBoxID != 102 {
		t.Fatalf("expected Wave Race 64 match, got %+v", out[1])
	}
	if out[1].Icon == nil || *out[1].Icon != waveIcon {
		t.Fatalf("expected fallback to provider Icon %q, got %v", waveIcon, out[1].Icon)
	}
	if out[1].ReleaseDate == nil || *out[1].ReleaseDate != "1996" {
		t.Fatalf("expected release year fallback 1996, got %v", out[1].ReleaseDate)
	}

	// 3. Super Mario Bros.: must NOT match Super Mario Bros. 3!
	if out[2].LaunchBoxID != nil || out[2].MetadataSource.Provider != "none" || out[2].Title != "Super Mario Bros." {
		t.Fatalf("expected sequence mismatch to prevent SMB1 -> SMB3 false positive, got %+v", out[2])
	}

	// 4. Curated alias Amiga 500 -> Commodore Amiga
	if out[3].LaunchBoxID == nil || *out[3].LaunchBoxID != 301 {
		t.Fatalf("expected curated alias match for Amiga 500 -> Commodore Amiga, got %+v", out[3])
	}
}

func TestEnricher_GameDetailsPreservesDownloadsAndFallbacksPerField(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	enricher := NewEnricher(dir, nil, nil)
	defer enricher.Close()

	provName := "Wave Race 64 (USA)"
	provDesc := "Provider jet-ski racing description."
	provPub := "Nintendo (Provider)"
	provIcon := "https://provider.example/waverace-cover.jpg"
	provShots := []string{"https://provider.example/waverace-1.jpg"}
	fn := "wave-race-64.z64"
	dlURL := "https://files.provider.example/wave-race-64.z64"

	// Case A: LaunchBox lacks description, publisher, icon, screenshots for Wave Race 64 -> keeps provider fields!
	waveDetails := domain.GameDetails{
		Name:        &provName,
		Description: &provDesc,
		Publisher:   &provPub,
		Regions:     []string{"USA"},
		Icon:        &provIcon,
		Screenshots: provShots,
		Downloads:   []domain.DownloadDetails{{Filename: &fn, DownloadURL: &dlURL}},
	}
	enrichedWave := enricher.EnrichGameDetails(context.Background(), waveDetails, ports.GameLookupHint{
		Title:    "Wave Race 64",
		Platform: "Nintendo 64",
	})
	if enrichedWave.Description == nil || *enrichedWave.Description != provDesc {
		t.Fatalf("expected fallback to provider Description, got %v", enrichedWave.Description)
	}
	if enrichedWave.Publisher == nil || *enrichedWave.Publisher != provPub {
		t.Fatalf("expected fallback to provider Publisher, got %v", enrichedWave.Publisher)
	}
	if enrichedWave.Icon == nil || *enrichedWave.Icon != provIcon {
		t.Fatalf("expected fallback to provider Icon, got %v", enrichedWave.Icon)
	}
	if len(enrichedWave.Screenshots) != 1 || enrichedWave.Screenshots[0] != provShots[0] {
		t.Fatalf("expected fallback to provider Screenshots, got %v", enrichedWave.Screenshots)
	}
	if enrichedWave.Developer == nil || *enrichedWave.Developer != "Nintendo EAD" {
		t.Fatalf("expected LaunchBox Developer added, got %v", enrichedWave.Developer)
	}
	if len(enrichedWave.Downloads) != 1 || *enrichedWave.Downloads[0].DownloadURL != dlURL {
		t.Fatalf("downloads must remain intact: %+v", enrichedWave.Downloads)
	}

	// Case B: Super Mario 64 has full LaunchBox metadata -> overrides metadata while keeping Downloads and ROM Regions
	smName := "Super Mario 64 (U) [!]"
	smDesc := "Short provider text"
	smIcon := "https://provider.example/old-sm64.jpg"
	smStars := 3.5
	smReviews := 5
	smDetails := domain.GameDetails{
		Name:         &smName,
		Description:  &smDesc,
		StarsRate:    &smStars,
		ReviewsCount: &smReviews,
		Regions:      []string{"USA"},
		Icon:         &smIcon,
		Downloads:    []domain.DownloadDetails{{Filename: &fn, DownloadURL: &dlURL}},
	}
	enrichedSM := enricher.EnrichGameDetails(context.Background(), smDetails, ports.GameLookupHint{
		LaunchBoxID: 101,
	})
	if enrichedSM.Name == nil || *enrichedSM.Name != "Super Mario 64" {
		t.Fatalf("expected LaunchBox Name, got %v", enrichedSM.Name)
	}
	if enrichedSM.OriginalIcon == nil || *enrichedSM.OriginalIcon != smIcon {
		t.Fatalf("expected OriginalIcon preserved as %q, got %v", smIcon, enrichedSM.OriginalIcon)
	}
	if enrichedSM.Description == nil || *enrichedSM.Description != "Classic 3D platformer starring Mario." {
		t.Fatalf("expected LaunchBox Description, got %v", enrichedSM.Description)
	}
	if enrichedSM.ReleaseDate == nil || *enrichedSM.ReleaseDate != "1996-09-29" {
		t.Fatalf("expected trimmed LaunchBox ReleaseDate 1996-09-29, got %v", enrichedSM.ReleaseDate)
	}
	if enrichedSM.StarsRate == nil || *enrichedSM.StarsRate != 4.7 || enrichedSM.ReviewsCount == nil || *enrichedSM.ReviewsCount != 320 {
		t.Fatalf("expected LaunchBox rating 4.7 (320), got %v (%v)", enrichedSM.StarsRate, enrichedSM.ReviewsCount)
	}
	if len(enrichedSM.Screenshots) != 2 {
		t.Fatalf("expected 2 LaunchBox screenshots, got %v", enrichedSM.Screenshots)
	}
	wantBox3D := BuildImageURL("Nintendo 64/Box - 3D/sm64-3d-na.png")
	if enrichedSM.Box3D == nil || *enrichedSM.Box3D != wantBox3D {
		t.Fatalf("expected North America Box - 3D %q, got %v", wantBox3D, enrichedSM.Box3D)
	}
	wantBackground := BuildImageURL("Nintendo 64/Fanart - Background/bg-01.jpg")
	if enrichedSM.Background == nil || *enrichedSM.Background != wantBackground {
		t.Fatalf("expected first Fanart - Background %q, got %v", wantBackground, enrichedSM.Background)
	}
	wantClearLogo := BuildImageURL("Nintendo 64/Clear Logo/sm64-logo.png")
	if enrichedSM.ClearLogo == nil || *enrichedSM.ClearLogo != wantClearLogo {
		t.Fatalf("expected Clear Logo %q, got %v", wantClearLogo, enrichedSM.ClearLogo)
	}
	if len(enrichedSM.Genres) != 2 || enrichedSM.ESRB == nil || *enrichedSM.ESRB != "E - Everyone" {
		t.Fatalf("expected genres & ESRB populated, got genres=%v esrb=%v", enrichedSM.Genres, enrichedSM.ESRB)
	}
	if len(enrichedSM.Regions) != 1 || enrichedSM.Regions[0] != "USA" {
		t.Fatalf("expected ROM-specific provider Regions preserved, got %v", enrichedSM.Regions)
	}
	if len(enrichedSM.Downloads) != 1 || *enrichedSM.Downloads[0].DownloadURL != dlURL {
		t.Fatalf("downloads must remain untouched: %+v", enrichedSM.Downloads)
	}
	if enrichedSM.MetadataSource == nil || *enrichedSM.MetadataSource != "launchbox" {
		t.Fatalf("expected metadata_source=launchbox, got %v", enrichedSM.MetadataSource)
	}
}

func TestEnricher_RealLocalDatabaseSmoke(t *testing.T) {
	realDataDir := filepath.Join("..", "..", "..", "..", "contexto", "launchbox-metadata", "data")
	if _, err := os.Stat(filepath.Join(realDataDir, "launchbox.db")); err != nil {
		t.Skipf("real local LaunchBox database not present: %v", err)
	}

	catRepo := catalog.NewFileRepository(filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json"))
	enricher := NewEnricher(realDataDir, catRepo, nil)
	defer enricher.Close()

	if !enricher.IsReady() {
		t.Fatalf("expected real local LaunchBox database to initialize cleanly")
	}

	n64 := "Nintendo 64"
	ps2 := "PlayStation 2"
	smProvIcon := "https://provider.example/sm64.jpg"
	gowProvIcon := "https://provider.example/gow.jpg"

	groups := enricher.EnrichGroupedGames(context.Background(), []domain.GroupedGame{
		{
			ID:             "real-sm64",
			Title:          "Super Mario 64 (USA)",
			CanonicalQuery: "super mario 64",
			Platform:       &n64,
			Icon:           &smProvIcon,
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
		},
		{
			ID:             "real-gow",
			Title:          "God of War (USA)",
			CanonicalQuery: "god of war",
			Platform:       &ps2,
			Icon:           &gowProvIcon,
			MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
		},
	})

	for _, g := range groups {
		if g.MetadataSource.Provider != "launchbox" || g.LaunchBoxID == nil || *g.LaunchBoxID <= 0 {
			t.Fatalf("expected real LaunchBox match for %q (%v), got %+v", g.Title, g.Platform, g)
		}
		if g.Icon == nil || *g.Icon == "" {
			t.Fatalf("expected LaunchBox cover URL for %q", g.Title)
		}
		t.Logf("matched %q (%v) -> lb_id=%d title=%q stars=%v icon=%q genres=%v",
			g.CanonicalQuery, *g.Platform, *g.LaunchBoxID, g.Title, g.StarsRate, *g.Icon, g.Genres)
	}

	details := enricher.EnrichGameDetails(context.Background(), domain.GameDetails{}, ports.GameLookupHint{
		LaunchBoxID: *groups[0].LaunchBoxID,
	})
	if details.Description == nil || len(details.Screenshots) == 0 || details.Developer == nil {
		t.Fatalf("expected full LaunchBox details (overview, developer, screenshots) for Super Mario 64, got %+v", details)
	}
	t.Logf("details for %q: dev=%q pub=%q stars=%v (%v reviews) screenshots=%d",
		*details.Name, *details.Developer, *details.Publisher, *details.StarsRate, *details.ReviewsCount, len(details.Screenshots))
}

func TestPickBox3DFromGrouped_PrefersEnglishRegions(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	makeDTO := func(region, file string) ImageDTO {
		return ImageDTO{
			Type:     "Box - 3D",
			Region:   strPtr(region),
			FileName: file,
			URL:      BuildImageURL(file),
		}
	}

	// North America beats France and Japan.
	got := pickBox3DFromGrouped(map[string][]ImageDTO{
		"Box - 3D": {
			makeDTO("France", "fr.png"),
			makeDTO("Japan", "jp.png"),
			makeDTO("North America", "na.png"),
		},
	})
	if got == nil || *got != BuildImageURL("na.png") {
		t.Fatalf("expected North America Box - 3D, got %v", got)
	}

	// United Kingdom / Australia / Canada / World beat France, Germany, and Japan.
	for _, enRegion := range []string{"United Kingdom", "Australia", "Canada", "World"} {
		got = pickBox3DFromGrouped(map[string][]ImageDTO{
			"Box - 3D": {
				makeDTO("France", "fr.png"),
				makeDTO("Germany", "de.png"),
				makeDTO("Japan", "jp.png"),
				makeDTO(enRegion, "en.png"),
			},
		})
		if got == nil || *got != BuildImageURL("en.png") {
			t.Fatalf("expected %s to beat non-English regions, got %v", enRegion, got)
		}
	}

	// Europe beats France and Japan when no primary English region exists.
	got = pickBox3DFromGrouped(map[string][]ImageDTO{
		"Box - 3D": {
			makeDTO("France", "fr.png"),
			makeDTO("Japan", "jp.png"),
			makeDTO("Europe", "eu.png"),
		},
	})
	if got == nil || *got != BuildImageURL("eu.png") {
		t.Fatalf("expected Europe Box - 3D over France/Japan, got %v", got)
	}
}

func TestEnricher_ResolveGameMedia(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	enricher := NewEnricher(dir, nil, nil)
	defer enricher.Close()

	matched := enricher.ResolveGameMedia(context.Background(), ports.GameLookupHint{
		Title:    "Super Mario 64",
		Platform: "Nintendo 64",
	})
	if !matched.Found || matched.LaunchBoxID == nil || *matched.LaunchBoxID != 101 {
		t.Fatalf("expected LaunchBox match for Super Mario 64, got %+v", matched)
	}
	if matched.Box3D == nil || *matched.Box3D != BuildImageURL("Nintendo 64/Box - 3D/sm64-3d-na.png") {
		t.Fatalf("expected North America Box - 3D URL, got %v", matched.Box3D)
	}
	if matched.ClearLogo == nil || *matched.ClearLogo != BuildImageURL("Nintendo 64/Clear Logo/sm64-logo.png") {
		t.Fatalf("expected Clear Logo URL, got %v", matched.ClearLogo)
	}
	if matched.Background == nil || *matched.Background != BuildImageURL("Nintendo 64/Fanart - Background/bg-01.jpg") {
		t.Fatalf("expected Background URL, got %v", matched.Background)
	}
	if len(matched.Screenshots) != 2 {
		t.Fatalf("expected 2 screenshots, got %d (%v)", len(matched.Screenshots), matched.Screenshots)
	}

	unmatched := enricher.ResolveGameMedia(context.Background(), ports.GameLookupHint{
		Title:    "Nonexistent Game Title XYZ",
		Platform: "Nintendo 64",
	})
	if unmatched.Found {
		t.Fatalf("expected Found == false for unmatched game, got %+v", unmatched)
	}
}

func TestEnricher_EnrichSearchResults(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	catRepo := catalog.NewFileRepository(filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json"))
	enricher := NewEnricher(dir, catRepo, nil)
	defer enricher.Close()

	vimmTitle := "Super Mario 64 (USA)"
	vimmURL := "https://vimm.net/vault/1234"
	providerTitle := "Super Mario 64 (U)"
	providerURL := "https://romsfun.com/sm64"
	providerIcon := "https://romsfun.com/sm64.jpg"
	unknownTitle := "Totally Unknown Homebrew XYZ"
	unknownURL := "https://example.test/unknown"
	n64 := "Nintendo 64"

	enriched := enricher.EnrichSearchResults(context.Background(), []domain.SearchResult{
		{Title: &vimmTitle, URL: &vimmURL, Icon: nil, Console: nil},
		{Title: &providerTitle, URL: &providerURL, Icon: &providerIcon, Console: &n64},
		{Title: &unknownTitle, URL: &unknownURL, Icon: nil, Console: &n64},
	}, n64)

	if len(enriched) != 3 {
		t.Fatalf("expected 3 results, got %d", len(enriched))
	}

	// 1. Vimm-style entry (Icon: nil, Console: nil resolved via ctxConsole) gets LaunchBox cover/rating/metadata and keeps OriginalIcon nil.
	first := enriched[0]
	if first.Title == nil || *first.Title != "Super Mario 64" {
		t.Fatalf("expected LaunchBox title Super Mario 64, got %v", first.Title)
	}
	if first.OriginalTitle == nil || *first.OriginalTitle != vimmTitle {
		t.Fatalf("expected OriginalTitle %q, got %v", vimmTitle, first.OriginalTitle)
	}
	if first.OriginalIcon != nil {
		t.Fatalf("expected OriginalIcon nil for Vimm entry without provider icon, got %v", *first.OriginalIcon)
	}
	wantCover := BuildImageURL("Nintendo 64/Box - Front/Super Mario 64-01.jpg")
	if first.Icon == nil || *first.Icon != wantCover {
		t.Fatalf("expected LaunchBox cover %q, got %v", wantCover, first.Icon)
	}
	if first.LaunchBoxID == nil || *first.LaunchBoxID != 101 || first.MetadataSource == nil || *first.MetadataSource != "launchbox" {
		t.Fatalf("expected LaunchBox ID 101 and metadata_source=launchbox, got %+v", first)
	}
	if first.StarsRate == nil || *first.StarsRate != 4.7 || first.ReviewsCount == nil || *first.ReviewsCount != 320 {
		t.Fatalf("expected rating 4.7 (320 reviews), got stars=%v reviews=%v", first.StarsRate, first.ReviewsCount)
	}
	if first.Developer == nil || *first.Developer != "Nintendo EAD" || first.Publisher == nil || *first.Publisher != "Nintendo" {
		t.Fatalf("expected Nintendo EAD / Nintendo, got dev=%v pub=%v", first.Developer, first.Publisher)
	}
	if first.ReleaseDate == nil || *first.ReleaseDate != "1996-09-29" || len(first.Genres) != 2 {
		t.Fatalf("expected release date and genres populated, got rel=%v genres=%v", first.ReleaseDate, first.Genres)
	}

	// 2. Provider with existing cover preserves OriginalIcon.
	second := enriched[1]
	if second.OriginalIcon == nil || *second.OriginalIcon != providerIcon {
		t.Fatalf("expected OriginalIcon %q preserved, got %v", providerIcon, second.OriginalIcon)
	}
	if second.Icon == nil || *second.Icon != wantCover {
		t.Fatalf("expected LaunchBox cover %q overriding provider icon, got %v", wantCover, second.Icon)
	}

	// 3. Unmatched entry falls back untouched.
	third := enriched[2]
	if third.Title == nil || *third.Title != unknownTitle || third.LaunchBoxID != nil || third.MetadataSource != nil {
		t.Fatalf("expected unmatched result untouched, got %+v", third)
	}
}

func TestEnricher_ResolveGameDetails(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	catRepo := catalog.NewFileRepository(filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json"))
	enricher := NewEnricher(dir, catRepo, nil)
	defer enricher.Close()

	details, ok := enricher.ResolveGameDetails(context.Background(), ports.GameLookupHint{
		Title:    "Super Mario 64",
		Platform: "Nintendo 64",
	})
	if !ok {
		t.Fatalf("expected ResolveGameDetails match for Super Mario 64")
	}
	if details.Name == nil || *details.Name != "Super Mario 64" {
		t.Fatalf("expected LaunchBox name Super Mario 64, got %v", details.Name)
	}
	if details.Description == nil || *details.Description == "" {
		t.Fatalf("expected LaunchBox overview description")
	}
	if details.LaunchBoxID == nil || *details.LaunchBoxID != 101 || details.MetadataSource == nil || *details.MetadataSource != "launchbox" {
		t.Fatalf("expected LaunchBoxID 101 & metadata_source=launchbox, got %+v", details)
	}
	if details.Developer == nil || *details.Developer != "Nintendo EAD" || details.Publisher == nil || *details.Publisher != "Nintendo" {
		t.Fatalf("expected Nintendo EAD / Nintendo, got dev=%v pub=%v", details.Developer, details.Publisher)
	}
	if details.Box3D == nil || details.ClearLogo == nil || details.Background == nil || len(details.Screenshots) != 2 {
		t.Fatalf("expected full LaunchBox artwork & 2 screenshots, got %+v", details)
	}

	if _, found := enricher.ResolveGameDetails(context.Background(), ports.GameLookupHint{
		Title:    "Nonexistent Game Title XYZ",
		Platform: "Nintendo 64",
	}); found {
		t.Fatalf("expected found=false for unmatched game")
	}
}

func TestEnricher_CanceledContextDoesNotPoisonPlatformOrMatchCache(t *testing.T) {
	dir := buildTestLaunchBoxDir(t)
	catRepo := catalog.NewFileRepository(filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json"))
	enricher := NewEnricher(dir, catRepo, nil)
	defer enricher.Close()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, found := enricher.ResolveGameDetails(canceledCtx, ports.GameLookupHint{
		Title:    "Super Mario 64",
		Platform: "N64",
	}); found {
		t.Fatalf("expected canceled lookup to return found=false")
	}

	n64 := "N64"
	grouped := enricher.EnrichGroupedGames(canceledCtx, []domain.GroupedGame{{
		ID:             "g-canceled",
		Title:          "Super Mario 64",
		CanonicalQuery: "super mario 64",
		Platform:       &n64,
		MetadataSource: domain.GroupMetadataSource{Provider: "none", Policy: similarity.MetadataPolicyNone},
	}})
	if grouped[0].LaunchBoxID != nil {
		t.Fatalf("expected canceled EnrichGroupedGames not to match")
	}

	details, found := enricher.ResolveGameDetails(context.Background(), ports.GameLookupHint{
		Title:    "Super Mario 64",
		Platform: "N64",
	})
	if !found || details.LaunchBoxID == nil || *details.LaunchBoxID != 101 {
		t.Fatalf("expected fresh lookup to succeed without poisoned caches, got found=%v details=%+v", found, details)
	}
	if details.Description == nil || details.Developer == nil || details.Box3D == nil {
		t.Fatalf("expected full LaunchBox metadata after canceled request, got %+v", details)
	}
}
