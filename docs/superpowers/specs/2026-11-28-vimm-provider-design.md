# Vimm's Lair Provider Design

> Histórico: esta proposta foi substituída pelo manifesto declarativo `api/providers/vimm.yaml` e pelo resolvedor genérico configurado em YAML.

## Goal

Add Vimm's Lair as a first-class catalog provider with ID `vimm` and domain
`vimm.net`. The provider must support catalog search, console-filtered search,
game details, available media versions, and managed download resolution while
using the existing stateful Turnstile module only when Vimm actually presents a
challenge.

## Scope

The implementation will:

- add a backend provider package at
  `api/internal/infrastructure/providers/vimm`;
- register the provider in the server composition root;
- receive the 2Captcha credential at request time from the local CAPTCHAS settings without exposing it;
- add Vimm mappings to supported consoles in
  `contexto/consoles-definitive.json`;
- add one frontend provider definition for `vimm`;
- parse search results and game pages from captured Vimm HTML;
- resolve dynamic `dl*.vimm.net` downloads with fresh page tokens;
- include offline unit and integration-style tests with local HTTP fixtures.

Live Vimm requests and paid 2Captcha calls will not be part of the automated
test suite.

## Architecture

### Provider boundary

`vimm.Provider` will implement the normal `ports.Provider` contract plus the
optional contracts needed by Vimm:

- `CustomConsoleSearcher` for Vimm's `system=<slug>` searches;
- `ConsoleSearchRuleProvider` for catalog host and console matching rules;
- `ResultURLValidator` for numeric `/vault/<id>` result URLs;
- `RomCodeSpecProvider` for compact ROM codes;
- `ProgressiveDetailsProvider` for metadata and download snapshots;
- `CustomDownloadResolver` for dynamic download URLs.

Vimm-specific HTML, URL, challenge, and download rules remain inside this
package. The application layer will continue to depend only on the existing
provider interfaces.

### Session creation

Every top-level provider operation creates a fresh `session.SessionClient`.
This prevents cookie leakage between concurrent users and keeps the challenge
cookie, page request, and download-token request in the same operation.

The provider constructor receives a narrow session factory. Production wiring
creates clients configured with:

- the API key saved in the local CAPTCHAS settings and forwarded only to the local API;
- the configured request timeout;
- a stable browser-compatible user agent;
- the existing redirect limit.

Tests inject fake sessions and never use the network or a real API key.

### Lazy Turnstile flow

The current Vimm case resolver always solves a challenge. It will be extended
with an access method that:

1. performs a safe GET using the stateful session;
2. returns immediately for a successful normal Vimm page;
3. recognizes a supported Turnstile challenge by its sitekey markup;
4. invokes the existing solve-and-submit flow only for that challenge;
5. returns the final page from the same cookie jar.

An ordinary non-challenge HTTP error is returned as an upstream error and does
not consume a 2Captcha credit. Redirects are validated before they are
followed.

## Search

### Global search

The provider uses Vimm's vault list endpoint with a normalized query. Returned
rows are parsed into `domain.SearchResult` values. Numeric vault links are
canonicalized to `https://vimm.net/vault/<id>`.

Fields absent from Vimm's search table remain `nil`; the provider will not
invent sizes, download counts, or dates. Region, version, rating, console, and
image data are populated only when present or safely derivable from the page.

### Console search

Console searches use:

`https://vimm.net/vault/?p=list&system=<VIMM_SLUG>&q=<QUERY>`

The console mapping stores each supported Vimm `system` slug. The provider
validates this slug against a fixed allowlist before constructing a request.
Unsupported mappings fail without making a request.

Vimm's captured filtered results do not expose conventional numbered
pagination, so `HasNextPage` remains false unless a recognized next-page link
is present in the returned HTML.

## Details and versions

The game page parser will extract available values without converting unknown
content into fabricated data:

- title from Vimm's base64 canvas data;
- region, version, rating, file name, format, and size;
- description metadata;
- cover/cart and screenshot URLs;
- all available media versions from Vimm's `allMedia` data;
- the selected download form action and token.

The progressive details implementation emits a metadata snapshot first and a
download-options snapshot second. The final value contains their merged data.
All media versions found on the page are exposed as distinct download options;
the currently selected version is not treated as the only available file.

## Download resolution

Download tokens are dynamic. `ResolveDownload` therefore fetches the game page
again through the lazy Turnstile flow, reparses the current media list, selects
the requested file index, and builds the effective GET URL expected by Vimm.

Safety rules:

- the game URL must be HTTPS on exactly `vimm.net` with numeric
  `/vault/<id>` path;
- download actions must be HTTPS after normalization;
- accepted download hosts are exact `dl.vimm.net` or `dl<digits>.vimm.net`;
- userinfo, custom ports, fragments, protocol-relative ambiguity, and unrelated
  subdomains are rejected;
- the selected media ID and token must come from the freshly fetched page;
- the expected filename, when supplied, must match the parsed option;
- no secret or Turnstile token is logged.

The resolver returns the request method, URL, referer, and filename through the
existing `domain.ProviderDownload` contract.

## Console mappings

Only canonical consoles already present in
`contexto/consoles-definitive.json` and supported by Vimm will receive a Vimm
mapping. Each mapping uses `name: "vimm"`, host `vimm.net`, the corresponding
Vimm system slug, and the existing catalog schema. Existing provider mappings
remain unchanged.

## Frontend

`src/config/providers.ts` receives exactly one provider definition:

- ID: `vimm`
- label: `Vimm's Lair`
- domain: `vimm.net`
- existing palette/texture values only

No frontend-specific scraping logic is added.

## Error handling

Errors will distinguish invalid inputs, unsafe upstream URLs, parsing failures,
missing challenge configuration, rejected challenges, and upstream HTTP
failures. Errors wrap their causes for `errors.Is` checks. Parser methods used
by the generic provider contract remain tolerant and return only valid rows;
network operations return actionable errors when a usable page cannot be
obtained.

## Verification

Tests will cover:

- search parsing and URL canonicalization;
- console search URL generation and slug allowlisting;
- normal-page access without invoking 2Captcha;
- challenge detection and delegated resolution;
- details parsing, base64 fields, multiple media versions, and nil preservation;
- dynamic download selection and expected-filename checks;
- malicious result, redirect, game, image, and download URLs;
- malformed or incomplete HTML;
- provider registration and console mappings;
- concurrent calls with isolated sessions.

Final verification commands:

```text
cd api && go vet ./... && go test -race ./...
npm test
npm run build
```
