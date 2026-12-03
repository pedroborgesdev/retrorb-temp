# Declarative Provider Manifests (`schema_version: 1`)

This directory is the default import folder for `.yaml` / `.yml` ROM source manifests loaded by Retrorb. There are **no built-in providers or site-specific Go adapters** — every source can be imported, reloaded, enabled/disabled, or removed via the **Fontes** screen (`/sources`) or directly inside `PROVIDER_MANIFEST_DIR`.

For AI-assisted authoring from HAR captures, use [`AI-HAR-TO-YAML.md`](./AI-HAR-TO-YAML.md). It defines the evidence workflow, security rules, request-cost recommendations, supported pipeline patterns, CAPTCHA contract, and mandatory validation checklist.

> Subdirectories such as `examples/` and `schema/` are **ignored** by the runtime loader.

## Quick Start

1. Open **Fontes** (`/sources`) in the UI and import a `.yaml` / `.yml` file, OR drop it directly into `api/providers/` (`PROVIDER_MANIFEST_DIR`).
2. Validate offline anytime with:

```bash
cd api
go run ./cmd/providerlint -dir ./providers
```

3. Use **Recarregar pasta** in `/sources` (or `POST /api/providers/reload`) if editing files on disk while the API is running.

## Manifest Structure

See [`schema/provider.schema.json`](./schema/provider.schema.json) for the machine-readable schema and the real manifests (`romsfun.yaml`, `romspure.yaml`, `romsgames.yaml`, `vimm.yaml`, `wowroms.yaml`) for complete examples including AJAX pipelines, embedded JSON, CAPTCHA challenges, and enrichment.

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
  - `presentation`: closed UI tokens — `palette` (`coral`, `orange`, `teal`, `gold`, `blue`, `green`) and `texture` (`dots`, `grid`).
- `network`:
  - `allowed_image_hosts` / `allowed_download_hosts`: explicit domain allowlists.
  - `allow_any_public_image_host` / `allow_any_public_download_host`: allows dynamic public CDN mirrors while preserving HTTPS + DNS public-IP pinning.
- `captcha` (optional): declares a challenge handled by the generic interpreter. `required: true`, `solver: 2captcha`, and `type: turnstile` make the source depend on the API key configured in **Configurações → CAPTCHAS**. `challenge_statuses` optionally lists HTTP statuses that represent the challenge page (for example `[404]` on Vimm); those responses are solved before ordinary status validation. `page_url` is the URL sent to the solver; `sitekey` is a normal extraction field; `action`, `data`, `page_data`, and `user_agent` map to optional Turnstile task fields. Omit optional fields that are absent from the captured challenge; in particular, a provider HTTP `User-Agent` is never copied implicitly to the solver. `submit` declares the POST URL, form and headers used to return `{{captcha_token}}` while preserving the request cookie session. The credential is never part of the YAML or provider request.
- `search`:
  - `request`: `method: GET`, `path`, optional `page_path`, optional `omit_page_on_first`, and `query`.
  - `results`: `selector`, optional `after_text`, one of `url_must_contain` / `url_must_contain_any`, one of `console_url_template` / `console_url_templates`, `pre_filter_before_enrich`, `max_items <= 200`, and `fields`.
  - `catalog_browse` (optional): for console pages opened without a text query. It can replace numeric pagination with a YAML-declared query sequence (`query_param` + up to 128 `values`, such as alphabetical sections), or declare a dedicated `request`, `results`, and `max_pages` feed such as a provider's popularity endpoint. Use `html_fragment: table_rows` when the endpoint returns bare `<tr>` elements.
  - `pagination.next`, `empty_on_404`, `unpaginated`, and optional `enrich` (`max_workers <= 6`, `only_if_missing`, `fields`).
- `console_search` (optional): explicit per-provider console search request and `consoles` list (`canonical_name` + `value`).
- `details`:
  - `request`: `method: GET`, `url: "{{game_url}}"`.
  - `vars`: variables extracted from the game page (e.g., `downloads_page_url`, `ajax_url`).
  - `fields`: `name`, `description`, `release_date`, `reviews_count`, `stars_rate`, `publisher`, `regions`, `icon`, `screenshots`.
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
