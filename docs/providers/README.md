# Declarative Provider Manifests (`schema_version: 1`)

This directory documents the `.yaml` / `.yml` ROM source manifests loaded by Retrorb from the external user-data plugins folder (`<userData>/retrorb/plugins`, overridable via `PROVIDER_MANIFEST_DIR`). There are **no built-in or bundled providers** — every source is managed externally via the **Fontes** screen (`/sources`) or directly inside `PROVIDER_MANIFEST_DIR`.

For AI-assisted authoring from HAR captures, use [`AI-HAR-TO-YAML.md`](./AI-HAR-TO-YAML.md). It defines the evidence workflow, security rules, request-cost recommendations, supported pipeline patterns, CAPTCHA contract, and mandatory validation checklist.

## Quick Start

1. Open **Fontes** (`/sources`) in the UI and import a `.yaml` / `.yml` file, OR drop it directly into your external plugins directory (`PROVIDER_MANIFEST_DIR` / `<userData>/retrorb/plugins`).
2. Validate offline anytime with:

```bash
cd api
go run ./cmd/providerlint -dir "$HOME/.config/retrorb/plugins"
```

3. Use **Recarregar pasta** in `/sources` (or `POST /api/providers/reload`) if editing files on disk while the API is running.

## CAPTCHA: 2Captcha ou FlareSolverr

Ao importar variantes de um mesmo site em **Fontes**, selecione a variante desejada
e desative as demais do mesmo site para evitar resultados duplicados.
`provider.catalog_source` permite reaproveitar o catálogo de consoles de uma fonte base;
o domínio deve coincidir com o da fonte original e aliases encadeados são rejeitados.

Configure em `api/.env`:

```dotenv
FLARESOLVERR_BINARY=/caminho/FlareSolverr/dist/flaresolverr/flaresolverr
FLARESOLVERR_ADDRESS=127.0.0.1:8191
FLARESOLVERR_AUTOSTART=true
```

Mantenha o diretório completo do build do fork, incluindo suas bibliotecas. O app
inicia e encerra seu próprio processo; a porta precisa estar livre. Não se conecta
a uma instância externa, pois requisições externas poderiam furar a fila.
Com `FLARESOLVERR_AUTOSTART=false`, inicia somente no primeiro desafio.

Um único adaptador é compartilhado pelos plugins, downloads e recargas de YAML.
Sua fila FIFO aceita 64 solicitações pendentes e executa **uma resolução por vez**.
Cada resolução cria uma sessão de navegador e a destrói antes de liberar a fila.
Cancelamento do cliente descarta o resultado, mas mantém a exclusão até a resolução
e a limpeza terminarem. Solicitações canceladas enquanto aguardam são ignoradas.
No Linux, uma falha encerra o processo e seus navegadores destacados; somente após
confirmar a limpeza o mesmo trabalho pode tentar mais uma vez, mantendo seu lugar
na fila. Cada tentativa tem até 60 segundos de resolução. Se a limpeza não puder
ser confirmada, novas sessões permanecem bloqueadas até reiniciar a API. No Linux, o encerramento
também remove processos de navegador destacados identificados pelo marcador exclusivo
da instância; não encerra outros navegadores do usuário.

`captcha.solver` aceita `2captcha` ou `flaresolverr`. Para FlareSolverr, declare
`type: turnstile` (Vimm) ou `type: cloudflare` (ROMsPure), `required` e
`challenge_statuses`; omita `page_url`, `sitekey`, `submit` e campos de token.
`required: false` é permitido para desafios Cloudflare condicionais. O adaptador
abre a URL desafiada, importa cookies e User-Agent e repete a requisição original
por HTTP, preservando formulários, Origin e Referer. FlareSolverr não exige chave paga.
O modo `2captcha`/`turnstile` mantém a extração e submissão de token já existentes;
`2captcha`/`cloudflare` usa o navegador pago existente, exigindo chave quando houver desafio.

`network.download_challenge.resolver` aceita `2captcha`, `flaresolverr` e o alias
legado `browser_2captcha`. Para arquivos protegidos, FlareSolverr obtém clearance na
raiz do host e o downloader repete a URL assinada original. O navegador não recebe
o arquivo inteiro. Clearance é mantido apenas em memória, separado por host e solver.
Um proxy local limita as conexões HTTPS do navegador ao host solicitado e à Cloudflare,
bloqueando recursos de anúncios que impediam o carregamento do Vimm.

Testes normais do projeto são offline (use `providerlint` no seu arquivo YAML externo).

## Manifest Structure

See [`schema/provider.schema.json`](./schema/provider.schema.json) for the machine-readable schema and [`examples/example-roms.yaml`](./examples/example-roms.yaml) for a normative example manifest.

### Top-Level Keys

- `schema_version`: must be `1`.
- `provider`:
  - `id`: unique identifier matching `^[a-z][a-z0-9_]{1,31}$`.
  - `label`: display name (1–80 chars).
  - `base_url`: `https://` origin without userinfo, port, query, or fragment.
  - `domain`: normalized hostname matching `base_url`.
  - `session` (optional, default `true`): keeps a generic cookie session for the provider. Set it to `false` only for intentionally stateless sources. CAPTCHA and multi-step requests reuse this session when enabled.
  - `timeout_seconds`: `1`–`60`.
  - `search_budget_seconds`: `1`–`120`.
  - `headers`: allowlist (`Accept`, `Accept-Language`, `Cache-Control`, `Origin`, `Referer`, `User-Agent`, `X-Requested-With`).
  - `presentation`: closed UI tokens — `palette` (`coral`, `orange`, `teal`, `gold`, `blue`, `green`) and `texture` (`dots`, `grid`). Optional `logo_url` defines the provider artwork: an absolute HTTPS URL (up to 2048 bytes, without credentials or custom ports). The UI loads it directly, including from a separate CDN; `network.allowed_image_hosts` applies to game images fetched through the API. Without `logo_url`, the UI displays the provider name. Logos are never selected by provider ID.
- `network`:
  - `allowed_image_hosts` / `allowed_download_hosts`: explicit domain allowlists.
  - `allow_any_public_image_host` / `allow_any_public_download_host`: allows dynamic public CDN mirrors while preserving HTTPS + DNS public-IP pinning.
  - All resolved addresses are validated before connecting. Pinned requests prefer IPv4 when both families are available, avoiding unusable IPv6 routes; IPv6-only destinations remain supported. The YAML contains hostnames, never pinned server IPs.
- `captcha` (optional): declares a challenge handled by the generic interpreter. `required: true`, `solver: 2captcha`, and `type: turnstile` make the source depend on the API key configured in **Configurações → CAPTCHAS**. `challenge_statuses` optionally lists HTTP statuses that represent the challenge page (for example `[404]` on Vimm); those responses are solved before ordinary status validation. `page_url` is the URL sent to the solver; `sitekey` is a normal extraction field; `action`, `data`, `page_data`, and `user_agent` map to optional Turnstile task fields. Omit optional fields that are absent from the captured challenge; in particular, a provider HTTP `User-Agent` is never copied implicitly to the solver. `submit` declares the POST URL, form and headers used to return `{{captcha_token}}` while preserving the request cookie session. The credential is never part of the YAML or provider request.
- `network.download_challenge` (optional): declares exact external file hosts where a Cloudflare challenge can occur for individual downloads. Use `type: cloudflare`, `required: false`, and `hosts`. A successful file probe remains available; only a declared host returning HTTP 403 with `cf-mitigated: challenge` is labeled as challenged. Add `resolver: 2captcha` (or the legacy `browser_2captcha`) to solve that challenge automatically during file verification when a 2Captcha key is configured. The resolver uses a hidden Chromium session to execute the challenge, obtains a host-scoped `cf_clearance` cookie, and retries the file before showing its availability. One clearance is reused for files on the same host; a solution is not guaranteed if Cloudflare changes its challenge or rejects the clearance. The CAPTCHA key and clearance cookie must not appear in YAML.
- `network.download_retry` (optional): applies to exact file `hosts` only after the user starts a download. `attempts: 3` allows three retries after the first failed attempt, including the download engine's initial range probe; `Retry-After` is respected for HTTP 429/503. `busy_statuses: [503]` keeps a resolved file available in game details when that host reports a temporary busy response, without retrying during the game-details probe. Permanent HTTP errors and cancelled downloads do not consume retries.
- `search`:
  - `request`: `method: GET` or `POST`, `path`, optional `page_path`, optional `omit_page_on_first`, `query`, and `form` (POST only, URL-encoded). Query and form share a limit of 32 parameters and the same placeholder rules; parameter names must be distinct across both. Configure headers under `provider.headers`.
  - `results`: `selector`, optional `after_text`, one of `url_must_contain` / `url_must_contain_any`, one of `console_url_template` / `console_url_templates`, `pre_filter_before_enrich`, `max_items <= 200`, and `fields`.
  - `catalog_browse` (optional): for console pages opened without a text query. It can replace numeric pagination with a YAML-declared query sequence (`query_param` + up to 128 `values`, such as alphabetical sections), or declare a dedicated `request`, `results`, and `max_pages` feed such as a provider's popularity endpoint. Use `html_fragment: table_rows` when the endpoint returns bare `<tr>` elements.
  - `pagination.next`, `empty_on_404`, `unpaginated`, and optional `enrich` (`max_workers <= 6`, `only_if_missing`, `fields`).
- `console_search` (optional): explicit per-provider console search request and `consoles` list (`canonical_name` + `value`).
  - Requests support GET or POST forms. Exactly one parameter across `query` and `form` must equal `{{query}}`; at most one may equal `{{page}}`. Console searches without pagination return an empty page after page 1. Catalog consult URLs are discovery metadata; the interpreter executes the transport declared in the manifest.
- `details`:
  - `request`: `method: GET`, `url: "{{game_url}}"`.
  - `fetch_page` (optional, default `true`): set to `false` when search results already point to files. Extraction starts with an empty HTML document and the validated result URL; use `from: page_url` and `download_pipeline.initial_item` to obtain the filename, metadata, and download URL. This avoids fetching binary files as HTML. Download availability and host validation still run normally.
  - `vars`: variables extracted from the game page (e.g., `downloads_page_url`, `ajax_url`).
  - `fields`: `name`, `console`, `description`, `release_date`, `reviews_count`, `stars_rate`, `publisher`, `regions`, `icon`, `screenshots`.
  - `downloads` OR `download_pipeline` (`page_steps`, `items` / `initial_item`, `before_resolve_steps`, `per_item_steps`, `max_workers <= 4`). Details resolve download targets for availability validation before enabling downloads.
  - `download_pipeline.items.from_json`: extracts an embedded JSON array/object using a bounded RE2 `pattern` and `group`; item fields then use `from: json` and `json_path`.
  - Pipeline steps may declaratively set `set_download_url`, `set_probe_method`, `set_probe_referer`, `set_query` (URL-encoded query parameters), and `set_form` (POST body) using previously extracted variables. Match the request actually sent by the browser, including changes made by JavaScript to the HTML form method.

### Extraction Sources (`from`)

- `text`: normalized descendant text.
- `paragraph_text`: visible text preserving `<br>` and `<p>` breaks.
- `html`: inner HTML (sanitized for textual fields).
- `attribute`: attribute named in `attribute`.
- `constant`: literal string in `value` (textual fields).
- `var`: variable name in `value` extracted earlier in the pipeline.
- `page_url`: current response URL.
- `regex`: Go RE2 `pattern` + `group` over HTML/selection.
- `json_ld`: `json_path` inside JSON-LD (`VideoGame` or recursive `..key[k=v]`).
- `json`: `json_path` inside JSON response bodies.
- `labeled_value`: iterates `row_selector`, matching `label_selector` (`label_exact` / `label_contains`) and extracting `value_selector`.

Optional scoping/filtering on any `FieldSpec`: `section_heading`, `text_contains`, `exclude_contains`, and nested `fallback` (depth <= 3).

### Allowed Transforms

- Scalars: `trim`, `collapse_whitespace`, `lowercase`, `uppercase`, `title_case`, `strip_tags`, `url_unescape`, `base64_decode`, `strip_commas`, `format_bytes`, `absolute_url`, `parse_int`, `parse_float`.
- Parameterized: `regex`, `replace`, `prefix`, `suffix`, `map_values`.

## Security & Operational Limits

- Max manifest size: `256 KiB`; regular `.yaml`/`.yml` files only (symlinks rejected).
- Strict YAML decoding: unknown keys, duplicate keys, anchors/aliases, custom tags, and multi-document streams are rejected.
- All HTTP requests remain HTTPS-only with DNS-pinned SSRF protection (loopback, private, link-local, and multicast IPs blocked on all hops and downloads).
