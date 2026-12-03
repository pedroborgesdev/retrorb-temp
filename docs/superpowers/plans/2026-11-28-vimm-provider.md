# Vimm's Lair Provider Implementation Plan

> Histórico: este plano de adapter Go específico foi substituído por `api/providers/vimm.yaml` e pelo runtime declarativo genérico.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Register Vimm's Lair as provider `vimm` with lazy Turnstile handling, global and console catalog search, parsed game versions, and fresh managed-download resolution.

**Architecture:** A focused `providers/vimm` package owns Vimm HTML and URL rules and obtains a new stateful session for each top-level operation. The existing Vimm Turnstile case gains a lazy page-access operation that returns normal pages without invoking 2Captcha and delegates to its existing paid flow only for recognized challenges. Existing provider interfaces remain unchanged.

**Tech Stack:** Go 1.24, `golang.org/x/net/html`, existing `session` and provider ports, JSON console catalog, React/TypeScript/Zod frontend, Go testing, Vitest, Vite.

**Spec:** `docs/superpowers/specs/2026-11-28-vimm-provider-design.md`

## Global Constraints

- Provider identity is exactly `id: "vimm"`, label `Vimm's Lair`, domain `vimm.net`.
- Read the 2Captcha credential from the request context populated by the local UI; never log or return it.
- Attempt normal access first and invoke 2Captcha only for a recognized Turnstile page.
- Use a fresh cookie session per top-level provider operation.
- Automated tests are offline and never submit a paid solve.
- Preserve absent upstream data as `nil`; do not fabricate metadata.
- Accept game URLs only at HTTPS `vimm.net/vault/<numeric-id>`.
- Accept download hosts only at exact `dl.vimm.net` or `dl<digits>.vimm.net`.
- Preserve all unrelated working-tree changes and do not create commits.

## Review Focus

- A Vimm 404 containing no Turnstile widget must fail without spending a 2Captcha credit; Task 1 tests this.
- Protocol-relative download actions must normalize to HTTPS before host validation, while encoded/userinfo/port tricks must be rejected; Task 3 tests this.
- Concurrent requests must not share cookies or challenge state; Task 2 tests factory invocation and isolated sessions.
- Malformed base64 and truncated `allMedia` JavaScript must yield partial safe details, never panic; Task 3 tests this.
- A stale expected filename or out-of-range file index must not resolve another file; Task 3 tests conflict/not-found behavior.

---

## File Structure

- `api/internal/infrastructure/session/turnstile.go`: expose read-only sitekey detection for lazy challenge classification.
- `api/internal/infrastructure/session/turnstile_test.go`: pin exported detector behavior.
- `api/internal/infrastructure/session/cases/case.go`: extend the narrow case session with the prepared-request operation already implemented by `SessionClient`.
- `api/internal/infrastructure/session/cases/vimm/resolver.go`: add normal-first `Open` flow while keeping `Resolve` as the paid challenge submission.
- `api/internal/infrastructure/session/cases/vimm/resolver_test.go`: test normal, challenge, error, and redirect flows offline.
- `api/internal/infrastructure/providers/vimm/provider.go`: provider identity, construction, session lifecycle, searches, optional provider contracts, and URL validation.
- `api/internal/infrastructure/providers/vimm/search.go`: Vimm result-table and pagination parsing.
- `api/internal/infrastructure/providers/vimm/details.go`: game metadata, canvas/base64, image, media-version, and form parsing.
- `api/internal/infrastructure/providers/vimm/download.go`: fresh-token file selection and safe download request construction.
- `api/internal/infrastructure/providers/vimm/provider_test.go`: provider behavior, security, parsing, downloads, and isolation tests with fixtures.
- `api/internal/transport/http/middleware/captcha.go`: accept the local `X-Captcha-API-Key` credential and attach it to the request context.
- `api/internal/config/config_test.go`: verify environment loading without exposing values.
- `api/cmd/server/main.go`: construct and register the Vimm provider/session factory.
- `contexto/consoles-definitive.json`: add Vimm mappings only to canonical supported consoles.
- `api/internal/infrastructure/catalog/file_repository_test.go`: verify Vimm mappings load and resolve safely.
- `src/config/providers.ts`: add the single frontend provider definition.
- `src/config/providers.test.ts`: assert Vimm-derived frontend maps and source validation.

### Task 1: Lazy Vimm Turnstile access

**Files:**
- Modify: `api/internal/infrastructure/session/turnstile.go`
- Modify: `api/internal/infrastructure/session/turnstile_test.go`
- Modify: `api/internal/infrastructure/session/cases/case.go`
- Modify: `api/internal/infrastructure/session/cases/vimm/resolver.go`
- Modify: `api/internal/infrastructure/session/cases/vimm/resolver_test.go`

**Interfaces:**
- Produces: `session.DetectTurnstileSiteKey(pageHTML string) (string, error)`.
- Produces: `(*vimm.Resolver).Open(ctx context.Context, target string) (*cases.Result, error)`.
- Preserves: `(*vimm.Resolver).Resolve(ctx context.Context, target string) (*cases.Result, error)` for the paid submission flow.

- [ ] **Step 1: Write failing detector tests**

Add tests asserting the exported detector returns the sitekey for supported widget/script markup and `ErrTurnstileSiteKeyNotFound` for ordinary HTML.

- [ ] **Step 2: Run the focused detector tests**

Run: `cd api && go test ./internal/infrastructure/session -run 'TestDetectTurnstileSiteKey'`

Expected: FAIL because `DetectTurnstileSiteKey` is undefined.

- [ ] **Step 3: Export the detector without duplicating parsing logic**

Add `func DetectTurnstileSiteKey(pageHTML string) (string, error)` and retain the existing internal callers through that function.

- [ ] **Step 4: Write failing `Open` tests**

Cover: safe 200 page returns without solver call; challenge page delegates once to `Resolve`; non-challenge 404 returns `ErrChallengeNotAccepted` without solving; invalid target fails before request; unsafe redirect is rejected.

- [ ] **Step 5: Run the focused Vimm case tests**

Run: `cd api && go test ./internal/infrastructure/session/cases/vimm -run 'TestResolverOpen'`

Expected: FAIL because `Open` is undefined.

- [ ] **Step 6: Implement normal-first access**

Implement `Open` with a prepared GET and `DoWithRedirectCheck`, classify the returned HTML using `session.DetectTurnstileSiteKey`, and call `Resolve` only when the detector succeeds. Return ordinary 2xx Vimm pages directly and reject other statuses.

- [ ] **Step 7: Verify Task 1**

Run: `cd api && go test -race ./internal/infrastructure/session/...`

Expected: PASS with no network access.

### Task 2: Provider construction and catalog search

**Files:**
- Create: `api/internal/infrastructure/providers/vimm/provider.go`
- Create: `api/internal/infrastructure/providers/vimm/search.go`
- Create: `api/internal/infrastructure/providers/vimm/provider_test.go`

**Interfaces:**
- Consumes: `(*casesvimm.Resolver).Open(context.Context, string) (*cases.Result, error)` from Task 1.
- Produces: `type SessionFactory func() (cases.Session, error)`.
- Produces: `func NewProvider(factory SessionFactory) *Provider`.
- Produces all `ports.Provider`, `ports.CustomConsoleSearcher`, `ports.ConsoleSearchRuleProvider`, `ports.ResultURLValidator`, and `ports.RomCodeSpecProvider` methods.

- [ ] **Step 1: Write failing identity, validation, and search tests**

Assert exact identity constants, empty query/page validation, global URL query encoding, console `system` encoding, numeric vault result validation, result parsing, explicit nils for unavailable fields, and no conventional next page in the captured fixture.

- [ ] **Step 2: Add security and isolation tests**

Reject HTTP, userinfo, custom ports, unrelated hosts, nonnumeric vault paths, backslashes/control characters, and unapproved console slugs. Run concurrent searches and assert the factory creates a separate fake session for every call.

- [ ] **Step 3: Run the focused provider tests**

Run: `cd api && go test ./internal/infrastructure/providers/vimm -run 'TestProvider|TestSearch|TestValidate|TestConcurrent'`

Expected: FAIL because the package is not implemented.

- [ ] **Step 4: Implement provider identity and safe session access**

Define constants `ProviderID`, `ProviderLabel`, `ProviderDomain`, `TimeoutSeconds`, and `BudgetSeconds`; make each operation acquire one session and open pages through the Task 1 resolver.

- [ ] **Step 5: Implement search parsing**

Parse Vimm result-table rows with `x/net/html`, canonicalize relative `/vault/<id>` links, read title/region/version/rating when present, derive the exact console heading when present, and build only safe `https://dl.vimm.net/image.php?type=box&id=<id>` icons.

- [ ] **Step 6: Implement global and console searches**

Build `/vault/?p=list&q=<query>` globally and `/vault/?p=list&system=<slug>&q=<query>` for console mappings. Treat page values above 1 as empty/non-paginated unless recognized navigation exists in HTML.

- [ ] **Step 7: Verify Task 2**

Run: `cd api && go test -race ./internal/infrastructure/providers/vimm`

Expected: PASS with no network access.

### Task 3: Details, versions, and managed downloads

**Files:**
- Create: `api/internal/infrastructure/providers/vimm/details.go`
- Create: `api/internal/infrastructure/providers/vimm/download.go`
- Modify: `api/internal/infrastructure/providers/vimm/provider.go`
- Modify: `api/internal/infrastructure/providers/vimm/provider_test.go`

**Interfaces:**
- Produces: `(*Provider).Details(ctx context.Context, gameURL string) (domain.GameDetails, error)`.
- Produces: `(*Provider).DetailsStream(ctx context.Context, gameURL string, emit func(domain.GameDetails)) (domain.GameDetails, error)`.
- Produces: `(*Provider).ResolveDownload(ctx context.Context, gameURL string, fileIndex int, expectedFilename *string) (domain.ProviderDownload, error)`.

- [ ] **Step 1: Write failing captured-page parser tests**

Use a minimal offline fixture modeled on vault `97893`. Assert decoded title `Mario Kart 7`, description, USA region, rating, cover/screenshot URLs, versions `1.0` and `1.1`, filenames, `.cci` type, and `575 MB`/`587 MB` sizes.

- [ ] **Step 2: Add malformed-input tests**

Assert malformed canvas base64 and truncated `allMedia` produce safe partial details without panic, absent fields stay nil, and unsafe image/form URLs are omitted.

- [ ] **Step 3: Write failing progressive-details tests**

Assert the first emitted snapshot contains metadata, the second contains all parsed downloads, and the returned details equal the merged final snapshot.

- [ ] **Step 4: Write failing download-resolution tests**

Assert a fresh page is opened, file indices select the matching media ID, the returned request is GET with current token/media ID and game referer, and filename/type/size match the selected version.

- [ ] **Step 5: Add download-security tests**

Accept `//dl3.vimm.net/` after HTTPS normalization and exact `dl.vimm.net`; reject HTTP, userinfo, ports, `dl3.vimm.net.evil`, arbitrary subdomains, missing token/media ID, stale expected filename, and out-of-range indices.

- [ ] **Step 6: Run the focused tests**

Run: `cd api && go test ./internal/infrastructure/providers/vimm -run 'TestDetails|TestResolveDownload'`

Expected: FAIL because details/download support is incomplete.

- [ ] **Step 7: Implement tolerant details/media parsing**

Parse HTML structurally and isolate the minimal `allMedia` object data needed for ID, base64 title, version, and size. Never execute page JavaScript. Return all valid versions and skip only malformed entries.

- [ ] **Step 8: Implement progressive details and fresh-token resolution**

Emit cloned snapshots, refetch through a new isolated session for `ResolveDownload`, select by stable file ordering, validate the expected filename, and construct the existing `domain.ProviderDownload` contract.

- [ ] **Step 9: Verify Task 3**

Run: `cd api && go test -race ./internal/infrastructure/providers/vimm`

Expected: PASS with no network access.

### Task 4: Runtime registration and console catalog

**Files:**
- Modify: `api/internal/config/config.go`
- Create or modify: `api/internal/config/config_test.go`
- Modify: `api/cmd/server/main.go`
- Modify: `contexto/consoles-definitive.json`
- Modify: `api/internal/infrastructure/catalog/file_repository_test.go`

**Interfaces:**
- Produces: a request-scoped CAPTCHA credential; no environment configuration is used.
- Consumes: `vimm.NewProvider(vimm.SessionFactory)` from Task 2.

- [ ] **Step 1: Write failing configuration tests**

Send `X-Captcha-API-Key` and assert the trimmed value is available only in the request context; assert a missing header yields an empty value.

- [ ] **Step 2: Implement runtime wiring**

Register the declarative Vimm manifest in `main.go`. The generic runtime creates `session.NewSessionClient` per solve with the request-scoped key, provider user agent, and bounded timeout.

- [ ] **Step 3: Add exact console mappings**

Append Vimm entries for canonical consoles present in the catalog and supported by the captured Vimm list, using these slug pairs:

`Atari 2600=Atari2600`, `Atari 5200=Atari5200`, `Atari 7800=Atari7800`, `Atari Jaguar=Jaguar`, `Atari Lynx=Lynx`, `Game Boy=GB`, `Game Boy Advance=GBA`, `Game Boy Color=GBC`, `Nintendo 3DS=3DS`, `Nintendo 64=N64`, `Nintendo DS=DS`, `Nintendo Entertainment System=NES`, `Nintendo GameCube=GameCube`, `Nintendo Virtual Boy=VB`, `Nintendo Wii=Wii`, `Nintendo Wii U=WiiU`, `PlayStation=PS1`, `PlayStation 2=PS2`, `PlayStation 3=PS3`, `PlayStation Portable=PSP`, `Sega CD=SegaCD`, `Sega Dreamcast=Dreamcast`, `Sega Game Gear=GG`, `Sega Genesis / Mega Drive=Genesis`, `Sega Master System=SMS`, `Sega Saturn=Saturn`, `Super Nintendo Entertainment System=SNES`, `TurboGrafx-16 / PC Engine=TG16`, `TurboGrafx-CD / PC Engine CD=TGCD`, `Xbox=Xbox`, and `Xbox 360=Xbox360`.

Each mapping uses `name: "vimm"`, `console_name: <slug>`, GET URL `https://vimm.net/vault/<slug>`, params `{"p":"list","system":<slug>}`, query search param `q`, and `paginated: false`.

- [ ] **Step 4: Add catalog-loading tests**

Assert the JSON remains valid, Vimm appears only on the exact supported canonical consoles, every Vimm URL is HTTPS on `vimm.net`, and every slug is in the provider allowlist.

- [ ] **Step 5: Verify Task 4**

Run: `cd api && go test -race ./internal/config ./internal/infrastructure/catalog ./cmd/server`

Expected: PASS and compile the production composition root without making requests.

### Task 5: Frontend provider definition

**Files:**
- Modify: `src/config/providers.ts`
- Modify: `src/config/providers.test.ts`

**Interfaces:**
- Produces: frontend source `vimm` with label `Vimm's Lair`, domain `vimm.net`, palette `blue`, texture `dots`, and no logo import.

- [ ] **Step 1: Write failing frontend configuration tests**

Assert `sourceSchema` accepts `vimm`, derived label/domain/theme maps contain the exact values, and `matchesSourceDomain` accepts HTTPS Vimm hosts while rejecting HTTP and suffix-confusion hosts.

- [ ] **Step 2: Run the focused test**

Run: `npm test -- src/config/providers.test.ts`

Expected: FAIL because `vimm` is not registered.

- [ ] **Step 3: Add the single provider definition**

Append `{ id: 'vimm', label: "Vimm's Lair", domain: 'vimm.net', palette: 'blue', texture: 'dots' }` to `PROVIDER_DEFINITIONS`. Do not add a placeholder logo.

- [ ] **Step 4: Verify Task 5**

Run: `npm test -- src/config/providers.test.ts`

Expected: PASS.

### Task 6: Full verification and review

**Files:**
- Modify only files required to fix failures attributable to Tasks 1-5.

**Interfaces:**
- Consumes all prior task outputs.
- Produces a buildable, race-tested backend and passing frontend suite.

- [ ] **Step 1: Format and statically inspect Go changes**

Run: `cd api && gofmt -w internal/infrastructure/session/turnstile.go internal/infrastructure/session/turnstile_test.go internal/infrastructure/session/cases/case.go internal/infrastructure/session/cases/vimm/resolver.go internal/infrastructure/session/cases/vimm/resolver_test.go internal/infrastructure/providers/vimm/*.go internal/config/config.go internal/config/config_test.go cmd/server/main.go`

Run: `cd api && go vet ./...`

Expected: both commands succeed.

- [ ] **Step 2: Run the backend race suite**

Run: `cd api && go test -race ./...`

Expected: PASS with no external network or paid solver calls.

- [ ] **Step 3: Run the frontend suite and production build**

Run: `npm test`

Run: `npm run build`

Expected: both commands succeed.

- [ ] **Step 4: Validate catalog JSON and inspect the diff**

Run: `jq empty contexto/consoles-definitive.json`

Run: `git diff --check`

Run: `git status --short`

Expected: valid JSON, no whitespace errors, and only intended/unrelated pre-existing working-tree changes. Do not commit or push.
