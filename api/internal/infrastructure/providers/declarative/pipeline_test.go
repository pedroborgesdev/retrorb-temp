package declarative

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/session"
)

func loadRealManifestByID(t *testing.T, id string) Manifest {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "providers")
	manifests, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir(%q) error = %v", dir, err)
	}
	for _, m := range manifests {
		if m.Provider.ID == id {
			return m
		}
	}
	t.Fatalf("manifest %q not found in %q", id, dir)
	return Manifest{}
}

func TestRealYAMLManifest_RomsFunPipeline(t *testing.T) {
	m := loadRealManifestByID(t, "romsfun")
	searchHTML := `<html><body>
	  <div class="rf-li">
	    <h3 class="rf-li-title"><a href="/roms/game-boy-advance/pokemon-sapphire.html">  Pokémon Sapphire  </a></h3>
	    <img src="https://cdn.romsfun.com/covers/sapphire.jpg" />
	    <div class="rf-li-stats-m">16.5 MB  45,320</div>
	  </div>
	  <a class="next" href="/browse-all-roms/page/2/?q=sapphire&sort=downloads">Next</a>
	</body></html>`
	gameHTML := `<html><body>
	  <h1>Pokémon Sapphire</h1>
	  <img class="rf-hero-thumb" src="/img/sapphire.jpg" />
	  <div class="revert page-content"><p>Classic Hoenn adventure.</p><p>Second line.</p></div>
	  <table>
	    <tr><td>Region</td><td><span class="rf-fl-n">USA</span><span class="rf-fl-n">Europe</span></td></tr>
	    <tr><td>Release Date</td><td>2003</td></tr>
	    <tr><td>Publisher</td><td>Nintendo</td></tr>
	  </table>
	  <div data-rateyo-rating="4.8"></div><span>(1,234 reviews)</span>
	  <div id="romGallery"><img data-src="https://img.example.net/screen1.png" /></div>
	  <a href="/roms/game-boy-advance/pokemon-sapphire/download/">Download ROM</a>
	</body></html>`
	downloadsListHTML := `<html><body>
	  <h2>Normal Download Links</h2>
	  <table><tbody>
	    <tr><td><a href="/roms/game-boy-advance/pokemon-sapphire/download/usa/">Pokemon Sapphire (USA).zip</a></td><td>ZIP</td><td>16.5 MB</td></tr>
	  </tbody></table>
	</body></html>`
	variantHTML := `<html><body>
	  <div id="download-container" data-ajax-url="/wp-admin/admin-ajax.php"></div>
	  <a id="download-link" href="https://fallback.cdn.test/sapphire.zip">Fallback</a>
	</body></html>`

	var lastSearchPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/browse-all-roms/page/2/":
			lastSearchPath = r.URL.Path
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(searchHTML))
		case "/roms/game-boy-advance/pokemon-sapphire.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(gameHTML))
		case "/roms/game-boy-advance/pokemon-sapphire/download/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(downloadsListHTML))
		case "/roms/game-boy-advance/pokemon-sapphire/download/usa/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(variantHTML))
		case "/wp-admin/admin-ajax.php":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			_ = r.ParseForm()
			if r.Form.Get("action") != "k_get_download" {
				http.Error(w, "bad action", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"data":{"download_url":"https://dl.cdn-romsfun.test/sapphire.zip"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	runner := newLocalTLSRunner(t, srv, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(romsfun) = %v", err)
	}

	page, err := prov.Search(context.Background(), "sapphire", 2)
	if err != nil {
		t.Fatalf("Search(romsfun) = %v", err)
	}
	if lastSearchPath != "/browse-all-roms/page/2/" || !page.HasNext || len(page.Results) != 1 {
		t.Fatalf("unexpected romsfun search page: path=%q hasNext=%v len=%d", lastSearchPath, page.HasNext, len(page.Results))
	}
	r0 := page.Results[0]
	if r0.Console == nil || *r0.Console != "Game Boy Advance" || r0.Downloads == nil || *r0.Downloads != 45320 || r0.Size == nil || *r0.Size != "16.5 MB" {
		t.Fatalf("unexpected romsfun search item: %+v", r0)
	}

	var stages int
	details, err := prov.DetailsStream(context.Background(), "https://romsfun.com/roms/game-boy-advance/pokemon-sapphire.html", func(_ domain.GameDetails) {
		stages++
	})
	if err != nil {
		t.Fatalf("DetailsStream(romsfun) = %v", err)
	}
	if stages < 3 {
		t.Fatalf("expected >=3 progressive emit snapshots, got %d", stages)
	}
	if details.Publisher == nil || *details.Publisher != "Nintendo" || details.ReviewsCount == nil || *details.ReviewsCount != 1234 {
		t.Fatalf("unexpected romsfun metadata: %+v", details)
	}
	if len(details.Downloads) != 1 || details.Downloads[0].DownloadURL == nil || *details.Downloads[0].DownloadURL != "https://dl.cdn-romsfun.test/sapphire.zip" {
		t.Fatalf("unexpected romsfun downloads: %+v", details.Downloads)
	}
}

func TestRealYAMLManifest_RomsPurePipelineAndEnrich(t *testing.T) {
	m := loadRealManifestByID(t, "romspure")
	searchHTML := `<html><body>
	  <article class="rom-item">
	    <h3>Pokémon Platinum</h3>
	    <a href="/roms/nintendo-ds/pokemon-platinum/"><img src="https://img.romspure.test/plat.png" /></a>
	    <span class="text-brand-muted truncate">Nintendo DS</span>
	    <span class="min-w-[24px]">64 MB</span>
	  </article>
	</body></html>`
	gameHTML := `<html><body>
	  <h1>Pokémon Platinum</h1>
	  <script type="application/ld+json">
	  {
	    "@context":"https://schema.org",
	    "@type":"VideoGame",
	    "name":"Pokémon Platinum",
	    "publisher":{"name":"Nintendo"},
	    "interactionStatistic":{"@type":"InteractionCounter","interactionType":"DownloadAction","userInteractionCount":706400},
	    "aggregateRating":{"ratingValue":"4.9","ratingCount":"320"}
	  }
	  </script>
	  <section><h2>Description</h2><div class="entry-content"><p>Sinnoh awaits.</p></div></section>
	  <div class="rs-info__tile"><span class="rs-info__k">Released</span><span class="rs-info__v">2009</span></div>
	  <div class="rs-info__tile"><span class="rs-info__k">Region</span><a href="#">USA</a></div>
	  <a href="/download/pokemon-platinum-12345">Download</a>
	</body></html>`
	dlPageHTML := `<html><body>
	  <a href="/download/pokemon-platinum-12345/1">
	    <span class="font-semibold break-words">Pokemon Platinum (USA).nds</span>
	    <span class="truncate">NDS</span>
	    <span class="shrink-0 font-semibold">48.36 MB</span>
	  </a>
	</body></html>`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/browse-roms/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(searchHTML))
		case "/roms/nintendo-ds/pokemon-platinum/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(gameHTML))
		case "/download/pokemon-platinum-12345":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(dlPageHTML))
		case "/wp-admin/admin-ajax.php":
			_ = r.ParseForm()
			w.Header().Set("Content-Type", "application/json")
			switch r.Form.Get("action") {
			case "romspure_get_nonce":
				_, _ = w.Write([]byte(`{"success":true,"data":{"nonce":"nonce-xyz"}}`))
			case "app_get_download_link":
				if r.Form.Get("post_id") == "12345" && r.Form.Get("index") == "1" && r.Form.Get("nonce") == "nonce-xyz" {
					_, _ = w.Write([]byte(`{"success":true,"data":{"url":"https://cdn.romspure.test/plat.nds"}}`))
					return
				}
				http.Error(w, "invalid params", http.StatusBadRequest)
			default:
				http.Error(w, "unknown action", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	runner := newLocalTLSRunner(t, srv, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(romspure) = %v", err)
	}

	page, err := prov.Search(context.Background(), "platinum", 1)
	if err != nil {
		t.Fatalf("Search(romspure) = %v", err)
	}
	if len(page.Results) != 1 || page.Results[0].Downloads == nil || *page.Results[0].Downloads != 706400 {
		t.Fatalf("expected enriched downloads=706400, got %+v", page.Results)
	}

	details, err := prov.Details(context.Background(), "https://romspure.cc/roms/nintendo-ds/pokemon-platinum/")
	if err != nil {
		t.Fatalf("Details(romspure) = %v", err)
	}
	if len(details.Downloads) != 1 || details.Downloads[0].DownloadURL == nil || *details.Downloads[0].DownloadURL != "https://cdn.romspure.test/plat.nds" {
		t.Fatalf("unexpected romspure downloads: %+v", details.Downloads)
	}
	if details.Downloads[0].Size == nil || *details.Downloads[0].Size != "48.36 MB" {
		t.Fatalf("unexpected romspure download size: %+v", details.Downloads[0])
	}
}

func TestRealYAMLManifest_RomsGamesMediaPipeline(t *testing.T) {
	m := loadRealManifestByID(t, "romsgames")
	searchHTML := `<html><body>
	  <a class="shadow-lg" href="/nintendo-ds-rom-pokemon-platinum/">
	    <img alt="Pokemon Platinum" src="/images/plat.png" />
	  </a>
	</body></html>`
	gameHTML := `<html><body>
	  <h1>Pokemon Platinum</h1>
	  <script type="application/ld+json">
	  {"@type":"VideoGame","name":"Pokemon Platinum","gamePlatform":"Nintendo DS","fileSize":"48.36 MB","description":"Sinnoh<br>Classic","publisher":"Nintendo","image":"https://img.rg.test/box.png"}
	  </script>
	  <div class="mb-4"><img src="/flags/us-flag.png" />USA</div>
	  <button data-media-id="7788">Download</button>
	</body></html>`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(searchHTML))
		case "/nintendo-ds-rom-pokemon-platinum/":
			if r.Method == http.MethodPost && r.URL.RawQuery == "download" {
				_ = r.ParseForm()
				if r.Form.Get("mediaId") != "7788" {
					http.Error(w, "bad mediaId", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"downloadName":"Pokemon%20Platinum.nds","downloadUrl":"https://dl.romsgames.test/plat.nds","media":{"size":50709000,"MediaResources":[{"mimeType":"application/octet-stream"}]}}`))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(gameHTML))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	runner := newLocalTLSRunner(t, srv, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(romsgames) = %v", err)
	}

	page, err := prov.Search(context.Background(), "platinum", 1)
	if err != nil {
		t.Fatalf("Search(romsgames) = %v", err)
	}
	if len(page.Results) != 1 || page.Results[0].Console == nil || *page.Results[0].Console != "Nintendo DS" {
		t.Fatalf("expected enriched romsgames console=Nintendo DS, got %+v", page.Results)
	}

	details, err := prov.Details(context.Background(), "https://www.romsgames.net/nintendo-ds-rom-pokemon-platinum/")
	if err != nil {
		t.Fatalf("Details(romsgames) = %v", err)
	}
	if len(details.Downloads) != 1 || details.Downloads[0].DownloadURL == nil || *details.Downloads[0].DownloadURL != "https://dl.romsgames.test/plat.nds" {
		t.Fatalf("unexpected romsgames downloads: %+v", details.Downloads)
	}
	if details.Downloads[0].Filename == nil || *details.Downloads[0].Filename != "Pokemon Platinum.nds" {
		t.Fatalf("unexpected unescaped filename: %+v", details.Downloads[0].Filename)
	}
	if details.Downloads[0].Size == nil || *details.Downloads[0].Size != "50.71 MB" {
		t.Fatalf("unexpected formatted bytes size: %v", details.Downloads[0].Size)
	}
}

func TestRealYAMLManifest_WowRomsFormAndResolve(t *testing.T) {
	m := loadRealManifestByID(t, "wowroms")
	searchHTML := `<html><body>
	  <ul><li class="element">
	    <a class="title-5" href="/en/isos/playstation-2/pokemon-platinum/123.html" title="Pokemon Platinum">Pokemon Platinum</a>
	    <img data-src="https://img.wow.test/plat.jpg" />
	    <a class="colorRed">Nintendo DS</a>
	    <span>File Size: 48 MB</span><span>Downloads: 1,500</span>
	  </li></ul>
	</body></html>`
	gameHTML := `<html><body>
	  <h1 id="page-product-title">Pokemon Platinum</h1>
	  <meta name="description" content="Download Pokemon Platinum ROM" />
	  <ul>
	    <li><span>Year</span>: <b>2009</b></li>
	    <li><span>Region</span>: <b>USA</b></li>
	    <li><span>File Name</span>: <b>Pokemon Platinum (USA).zip</b></li>
	    <li><span>File Size</span>: <b>48 MB</b></li>
	  </ul>
	  <a href="/en/roms/download/123.html">Download ROM</a>
	</body></html>`
	dlPageHTML := `<html><body>
	  <a href="/ajax/load-download?id=123">Load</a>
	  <form id="submitForm"><input name="token" value="tok99" /><input name="id" value="123" /></form>
	</body></html>`

	var lastSearchQuery string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/en/roms/list":
			lastSearchQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(searchHTML))
		case "/en/roms/nintendo-ds/pokemon-platinum/123.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(gameHTML))
		case "/en/roms/download/123.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(dlPageHTML))
		case "/ajax/load-download":
			k := r.URL.Query().Get("k")
			tVal := r.URL.Query().Get("t")
			if k == "" || len(tVal) != 32 {
				http.Error(w, "missing token params", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"s":true,"link":"https://cdn.wowroms.test/plat.zip"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	runner := newLocalTLSRunner(t, srv, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(wowroms) = %v", err)
	}

	page, err := prov.Search(context.Background(), "platinum", 1)
	if err != nil {
		t.Fatalf("Search(wowroms) = %v", err)
	}
	if strings.Contains(lastSearchQuery, "page=") || len(page.Results) != 1 {
		t.Fatalf("expected page param omitted on page=1, query=%q", lastSearchQuery)
	}
	if page.Results[0].URL == nil || *page.Results[0].URL != "https://wowroms.com/en/isos/playstation-2/pokemon-platinum/123.html" {
		t.Fatalf("expected WowRoms /isos/ result, got %+v", page.Results[0])
	}
	mapping := domain.ConsoleProvider{Consult: domain.ConsultConfig{URL: "https://wowroms.com/en/roms/list/playstation%2B2"}}
	if !prov.MatchesConsoleURL(*page.Results[0].URL, mapping) {
		t.Fatalf("expected /isos/playstation-2/ to match the PlayStation 2 console mapping")
	}

	resolved, err := prov.ResolveDownload(context.Background(), "https://wowroms.com/en/roms/nintendo-ds/pokemon-platinum/123.html", 0, nil)
	if err != nil {
		t.Fatalf("ResolveDownload(wowroms) = %v", err)
	}
	if resolved.Method != http.MethodPost || resolved.URL != "https://cdn.wowroms.test/plat.zip" || resolved.FormData["token"] != "tok99" {
		t.Fatalf("unexpected wowroms ResolveDownload: %+v", resolved)
	}
}

func TestRealYAMLManifest_VimmEmbeddedMediaAndGetDownload(t *testing.T) {
	m := loadRealManifestByID(t, "vimm")
	gameHTML := `<html><head>
	  <meta name="description" content="Golden Sun (USA) for the Game Boy Advance">
	</head><body>
	  <h2><canvas data-v="R29sZGVuIFN1bg=="></canvas></h2>
	  <table>
	    <tr><td>Region</td><td></td><td><img class="flag" title="USA"></td></tr>
	    <tr><td>Year</td><td></td><td>2001</td></tr>
	    <tr><td>Publisher</td><td></td><td>Nintendo</td></tr>
	    <tr><td>Overall</td><td></td><td>8.75 (120 votes)</td></tr>
	  </table>
	  <form id="dl-form" action="//dl3.vimm.net/" method="POST">
	    <input name="token" value="download+token/==">
	  </form>
	  <img src="//dl.vimm.net/image.php?type=box&amp;id=5360">
	  <div style="background-image:url('//dl.vimm.net/image.php?type=screen&amp;id=5360')"></div>
	  <script>let allMedia=[{"ID":9988,"GoodTitle":"R29sZGVuIFN1biAoVVNBKS5nYmE=","ZippedText":"16 MB","Mirror":["GBA"]}];</script>
	</body></html>`

	var solves atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/vault/5360" {
			http.NotFound(w, request)
			return
		}
		if request.Method == http.MethodPost {
			_ = request.ParseForm()
			if !hasTestCookie(request, "PHPSESSID", "session") || request.Form.Get("cf-turnstile-response") != "solved-token" {
				http.Error(w, "invalid challenge submission", http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "unlocked", Value: "yes", Path: "/", Secure: true})
			http.Redirect(w, request, "/vault/5360", http.StatusSeeOther)
			return
		}
		if !hasTestCookie(request, "unlocked", "yes") {
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "session", Path: "/", Secure: true})
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<div class="cf-turnstile" data-sitekey="vimm-site-key"></div>`))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(gameHTML))
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{m.Provider.Domain}, m.Provider.Headers)
	runner.captchaSolver = captchaSolverFunc(func(_ context.Context, _ string, input session.TurnstileRequest) (*session.TurnstileResult, error) {
		solves.Add(1)
		if input.URL != "https://vimm.net/vault/5360" || input.SiteKey != "vimm-site-key" {
			t.Fatalf("captcha must target the challenged vault page: %+v", input)
		}
		return &session.TurnstileResult{Token: "solved-token"}, nil
	})
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(vimm) = %v", err)
	}
	ctx := session.WithCaptchaAPIKey(context.Background(), "test-only-key")
	details, err := prov.Details(ctx, "https://vimm.net/vault/5360")
	if err != nil {
		t.Fatalf("Details(vimm) = %v", err)
	}
	if details.Name == nil || *details.Name != "Golden Sun" || details.ReleaseDate == nil || *details.ReleaseDate != "2001" || details.Publisher == nil || *details.Publisher != "Nintendo" {
		t.Fatalf("unexpected Vimm metadata: %+v", details)
	}
	if details.StarsRate == nil || *details.StarsRate != 8.75 || details.ReviewsCount == nil || *details.ReviewsCount != 120 {
		t.Fatalf("unexpected Vimm rating metadata: %+v", details)
	}
	if len(details.Downloads) != 1 {
		t.Fatalf("expected one Vimm media item, got %+v", details.Downloads)
	}
	download := details.Downloads[0]
	if download.Filename == nil || *download.Filename != "Golden Sun (USA).gba" || download.Type == nil || *download.Type != "GBA" || download.Size == nil || *download.Size != "16 MB" {
		t.Fatalf("unexpected Vimm download metadata: %+v", download)
	}
	if download.DownloadURL == nil || *download.DownloadURL != "https://dl3.vimm.net/?mediaId=9988&token=download%2Btoken%2F%3D%3D" || download.ProbeMethod != http.MethodGet || len(download.ProbeFormData) != 0 {
		t.Fatalf("Vimm details must expose the GET target for availability validation: %+v", download)
	}

	resolved, err := prov.ResolveDownload(ctx, "https://vimm.net/vault/5360", 0, nil)
	if err != nil {
		t.Fatalf("ResolveDownload(vimm) = %v", err)
	}
	if resolved.Method != http.MethodGet || resolved.URL != "https://dl3.vimm.net/?mediaId=9988&token=download%2Btoken%2F%3D%3D" || len(resolved.FormData) != 0 {
		t.Fatalf("unexpected Vimm resolved download: %+v", resolved)
	}
	if solves.Load() != 1 {
		t.Fatalf("provider session should reuse the solved challenge, got %d solves", solves.Load())
	}
}

func TestRealYAMLManifest_VimmSearchAndConsoleBrowse(t *testing.T) {
	m := loadRealManifestByID(t, "vimm")
	if m.Captcha == nil || strings.TrimSpace(m.Captcha.Action) != "" {
		t.Fatalf("Vimm live widget has no data-action; manifest must not synthesize one: %+v", m.Captcha)
	}
	tableHTML := `<html><body>
	  <table class="rounded centered cellpadding1 hovertable striped">
	    <tr><th>System</th><th>Title</th><th>Version</th></tr>
	    <tr><td><a href="/vault/GBA">GBA Browse</a></td><td>System link</td><td>-</td></tr>
	    <tr><td>GBA</td><td><a href="/vault/5360">  Golden Sun  </a></td><td>1.0</td></tr>
	    <tr><td>DS</td><td><a href="/vault/19402">Mario Kart DS</a></td><td>1.0</td></tr>
	  </table>
	</body></html>`
	topTenHTML := `<tr><td><a href="19402">Mario Kart DS</a></td></tr>
		<tr><td><a href="2955">Pokemon Platinum Version</a></td></tr>`

	var requests []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RequestURI())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/vault/ajax/loadTopTen.php" {
			_, _ = w.Write([]byte(topTenHTML))
			return
		}
		_, _ = w.Write([]byte(tableHTML))
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(vimm) = %v", err)
	}

	ctx := session.WithCaptchaAPIKey(context.Background(), "test-only-key")

	// 1. Global search omits page=1, skips non-numeric /vault/GBA system links, and marks unpaginated (HasNext=false).
	searchPage, err := prov.Search(ctx, "golden", 1)
	if err != nil {
		t.Fatalf("Search(vimm) = %v", err)
	}
	if len(requests) != 1 || !strings.HasPrefix(requests[0], "/vault/?") || strings.Contains(requests[0], "page=") || !strings.Contains(requests[0], "q=golden") {
		t.Fatalf("unexpected Vimm global search URI: %v", requests)
	}
	if searchPage.HasNext {
		t.Fatalf("expected HasNext=false for unpaginated Vimm text search")
	}
	if len(searchPage.Results) != 2 {
		t.Fatalf("expected 2 extracted rows (ignoring header/system links), got %+v", searchPage.Results)
	}
	if searchPage.Results[0].Title == nil || *searchPage.Results[0].Title != "Golden Sun" ||
		searchPage.Results[0].URL == nil || *searchPage.Results[0].URL != "https://vimm.net/vault/5360" ||
		searchPage.Results[0].Icon == nil || *searchPage.Results[0].Icon != "https://dl.vimm.net/image.php?type=box&id=5360" {
		t.Fatalf("unexpected Vimm search result[0]: %+v", searchPage.Results[0])
	}

	// 2. Empty console browse uses Vimm's monthly popularity feed and sets canonical Console.
	requests = nil
	paginated := false
	mapping := domain.ConsoleProvider{
		Name:        "vimm",
		ConsoleName: "DS",
		Consult: domain.ConsultConfig{
			Method: "GET",
			URL:    "https://vimm.net/vault/DS",
			Params: map[string]string{"p": "list", "system": "DS"},
			Pagination: domain.PaginationConfig{
				Mode:      "query",
				PageParam: "page",
			},
			Search: &domain.SearchConfig{Param: "q", Paginated: &paginated},
		},
	}
	entry := domain.ConsoleEntry{
		Name:             "Nintendo DS",
		CorrelativeNames: []string{"Nintendo DS"},
	}
	consolePage, err := prov.SearchConsole(ctx, entry, mapping, "", 1)
	if err != nil {
		t.Fatalf("SearchConsole(vimm) = %v", err)
	}
	if len(requests) != 1 || !strings.HasPrefix(requests[0], "/vault/ajax/loadTopTen.php?") ||
		!strings.Contains(requests[0], "system=DS") ||
		!strings.Contains(requests[0], "page=1") {
		t.Fatalf("unexpected Vimm console browse URI: %v", requests)
	}
	if !consolePage.HasNext {
		t.Fatalf("expected HasNext=true for page 1 of the 10-page popularity feed, got %+v", consolePage)
	}
	if len(consolePage.Results) != 2 || consolePage.Results[0].Console == nil || *consolePage.Results[0].Console != "Nintendo DS" ||
		consolePage.Results[0].Title == nil || *consolePage.Results[0].Title != "Mario Kart DS" ||
		consolePage.Results[0].URL == nil || *consolePage.Results[0].URL != "https://vimm.net/vault/19402" {
		t.Fatalf("expected results tagged with canonical 'Nintendo DS', got %+v", consolePage.Results)
	}

	requests = nil
	lastPage, err := prov.SearchConsole(ctx, entry, mapping, "", 10)
	if err != nil {
		t.Fatalf("SearchConsole(vimm page 10) = %v", err)
	}
	if lastPage.HasNext || len(requests) != 1 || !strings.Contains(requests[0], "page=10") {
		t.Fatalf("expected page 10 to be the final popularity page, requests=%v page=%+v", requests, lastPage)
	}
}

func TestRealYAMLManifest_VimmMultiFormatSelector(t *testing.T) {
	m := loadRealManifestByID(t, "vimm")

	// Case A: Wii U page (e.g. vault/128044) with <select id="dl_format"> listing .wua (0) and .wux (1),
	// where GoodTitle ends in .wux and only alt=0 (.wua) is available (AltZipped == "0").
	// Case B: Both .wua (alt=0) and .wux (alt=1) are available with distinct sizes.
	pageSingleFormat := `<html><body>
	  <h2><canvas data-v="TWFyaW8gS2FydCA4IChVU0Ep"></canvas></h2>
	  <select id="dl_format">
	    <option value="0">.wua</option>
	    <option value="1">.wux</option>
	    <option value="-1">?</option>
	  </select>
	  <form id="dl-form" action="//dl3.vimm.net/" method="POST">
	    <input type="hidden" name="token" value="tok_wiiu==">
	  </form>
	  <script>let allMedia=[{"ID":128044,"GoodTitle":"TWFyaW8gS2FydCA4IChVU0EpLnd1eA==","Zipped":"2500000","AltZipped":"0","ZippedText":"2.38 GB","AltZippedText":"0 KB"}];</script>
	</body></html>`

	pageDualFormat := `<html><body>
	  <h2><canvas data-v="TWFyaW8gS2FydCA4IChVU0Ep"></canvas></h2>
	  <select id="dl_format">
	    <option value="0">.wua</option>
	    <option value="1">.wux</option>
	    <option value="-1">?</option>
	  </select>
	  <form id="dl-form" action="//dl3.vimm.net/" method="POST">
	    <input type="hidden" name="token" value="tok_dual==">
	  </form>
	  <script>let allMedia=[{"ID":128055,"GoodTitle":"TWFyaW8gS2FydCA4IChVU0EpLnd1eA==","Zipped":"2500000","AltZipped":"18000000","ZippedText":"2.38 GB","AltZippedText":"17.1 GB"}];</script>
	</body></html>`

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/vault/128044":
			_, _ = w.Write([]byte(pageSingleFormat))
		case "/vault/128055":
			_, _ = w.Write([]byte(pageDualFormat))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{m.Provider.Domain}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner(vimm) = %v", err)
	}
	ctx := session.WithCaptchaAPIKey(context.Background(), "test-only-key")

	detailsA, err := prov.Details(ctx, "https://vimm.net/vault/128044")
	if err != nil {
		t.Fatalf("Details(single format wiiu) = %v", err)
	}
	if len(detailsA.Downloads) != 1 {
		t.Fatalf("expected 1 download when AltZipped=0, got %+v", detailsA.Downloads)
	}
	dlA := detailsA.Downloads[0]
	if dlA.Filename == nil || *dlA.Filename != "Mario Kart 8 (USA).wua" || dlA.Type == nil || *dlA.Type != "WUA" || dlA.Size == nil || *dlA.Size != "2.38 GB" {
		t.Fatalf("unexpected formatted single Vimm download: %+v", dlA)
	}
	if dlA.DownloadURL == nil || *dlA.DownloadURL != "https://dl3.vimm.net/?mediaId=128044&token=tok_wiiu%3D%3D" {
		t.Fatalf("expected default alt=0 omitted from URL, got %v", dlA.DownloadURL)
	}

	detailsB, err := prov.Details(ctx, "https://vimm.net/vault/128055")
	if err != nil {
		t.Fatalf("Details(dual format wiiu) = %v", err)
	}
	if len(detailsB.Downloads) != 2 {
		t.Fatalf("expected 2 downloads when both Zipped and AltZipped > 0, got %+v", detailsB.Downloads)
	}
	if *detailsB.Downloads[0].Type != "WUA" || *detailsB.Downloads[0].Filename != "Mario Kart 8 (USA).wua" || *detailsB.Downloads[0].Size != "2.38 GB" {
		t.Fatalf("unexpected primary format row: %+v", detailsB.Downloads[0])
	}
	if *detailsB.Downloads[1].Type != "WUX" || *detailsB.Downloads[1].Filename != "Mario Kart 8 (USA).wux" || *detailsB.Downloads[1].Size != "17.1 GB" {
		t.Fatalf("unexpected secondary format row: %+v", detailsB.Downloads[1])
	}
	if detailsB.Downloads[1].DownloadURL == nil || !strings.Contains(*detailsB.Downloads[1].DownloadURL, "alt=1") {
		t.Fatalf("expected alt=1 query param on secondary format URL, got %v", detailsB.Downloads[1].DownloadURL)
	}

	resAlt, err := prov.ResolveDownload(ctx, "https://vimm.net/vault/128055", 1, nil)
	if err != nil {
		t.Fatalf("ResolveDownload(dual index 1) = %v", err)
	}
	if !strings.Contains(resAlt.URL, "alt=1") || resAlt.Filename != "Mario Kart 8 (USA).wux" {
		t.Fatalf("unexpected ResolveDownload for alt=1 format: %+v", resAlt)
	}
}
