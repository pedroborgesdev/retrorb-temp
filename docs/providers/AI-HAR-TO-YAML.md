# Guia para IAs: converter HAR em provider YAML do Retrorb

Este documento é um contrato de trabalho para uma IA que receba um HAR, HTML, respostas JSON ou uma descrição de tráfego e precise criar um provider declarativo para o Retrorb.

O objetivo é produzir um arquivo `.yaml` compatível com o interpretador existente, sem criar código Go específico para o site e sem copiar credenciais ou tokens efêmeros da captura.

## 1. Fontes de verdade

Antes de gerar ou alterar um provider, leia nesta ordem:

1. [`schema/provider.schema.json`](./schema/provider.schema.json): formato aceito e enumerações.
2. [`README.md`](./README.md): visão resumida do formato.
3. O exemplo normativo [`examples/example-roms.yaml`](./examples/example-roms.yaml).
4. O validador real em `api/internal/infrastructure/providers/declarative/validator.go` quando houver dúvida entre o schema e o comportamento do runtime.

Não invente campos. O decoder rejeita campos desconhecidos, chaves duplicadas, anchors, aliases, merge keys, tags customizadas e múltiplos documentos YAML.

## 2. Contrato de saída para a IA

Ao receber um HAR, a IA deve entregar:

1. Uma síntese curta do fluxo observado, sem segredos.
2. Uma tabela de dependências indicando de onde vem cada valor dinâmico.
3. A classificação de peso do provider e a justificativa dos limites escolhidos.
4. Um único manifesto YAML completo.
5. O resultado da validação e dos testes executados.
6. Uma lista explícita de lacunas quando o HAR não contém evidência suficiente.

O manifesto deve representar somente comportamento comprovado pela captura ou por respostas fornecidas. Não suponha endpoints, seletores, parâmetros, console slugs, nomes de campos JSON ou etapas de CAPTCHA.

Se o fluxo exigir algo não suportado, pare e explique a lacuna. Não contorne a limitação com valores fixos retirados do HAR.

## 3. Segurança e privacidade do HAR

Um HAR pode conter credenciais reais. Antes de analisar ou citar seu conteúdo:

- Não copie `Cookie`, `Set-Cookie`, `Authorization`, `Proxy-Authorization`, chaves de API, tokens CSRF, `cf_clearance`, session IDs ou URLs assinadas para o YAML.
- Não inclua a chave do resolvedor de CAPTCHA. Ela é configurada pelo usuário em **Configurações → CAPTCHAS** e chega à API apenas durante a requisição.
- Trate valores que mudam entre sessões como dinâmicos. Extraia-os de uma resposta anterior com `vars` ou `extract_vars`.
- Só mantenha constantes comprovadamente estáveis, como `action` de um endpoint, um nome de parâmetro ou um slug de console.
- Não replique headers controlados pelo cliente, como `Host`, `Content-Length`, `Connection`, `Cookie`, `Sec-*` ou `Authorization`.
- Redija segredos também da explicação e dos logs de teste.

Pergunta obrigatória para cada valor do HAR: **isso é uma constante do protocolo ou apenas o valor capturado nesta sessão?**

Por padrão, cada provedor usa uma sessão HTTP genérica com cookies (`provider.session: true`). O campo pode ser omitido porque `true` é o default. Use `provider.session: false` somente quando o HAR comprovar que a fonte é totalmente stateless. Nunca desative a sessão em fluxos com CAPTCHA, cookies, redirects autenticados ou múltiplas requisições dependentes.

## 4. Como interpretar o HAR

### 4.1 Monte primeiro o grafo de requisições

Organize a captura nestes estágios:

| Estágio observado | Destino no YAML |
|---|---|
| Busca global | `search.request` + `search.results` |
| Busca/listagem por console | `console_search` ou regras do catálogo + `catalog_path`/`catalog_browse` |
| Página individual do jogo | `details.request`, `details.vars`, `details.fields` |
| Página intermediária de download | `download_pipeline.page_steps` |
| Lista de arquivos no HTML/JSON/script | `download_pipeline.items` |
| Nonce ou formulário compartilhado | `before_resolve_steps` |
| Requisição específica de cada arquivo | `per_item_steps` |
| Método/parâmetros usados no download final | `set_download_url`, `set_probe_method`, `set_query`, `set_form`, `set_probe_referer` |
| Desafio Turnstile | `captcha` |

Para cada seta do grafo, registre:

- método e URL;
- query string ou form body;
- status e redirects;
- tipo da resposta: HTML, JSON ou arquivo;
- header `Referer`/`Origin` realmente necessário;
- valor produzido e etapa que o consome;
- se o valor é estável, extraído ou calculado.

### 4.2 Identifique a requisição mínima reproduzível

Remova gradualmente headers e parâmetros decorativos e preserve apenas o que altera o resultado. O YAML deve modelar a requisição mínima comprovadamente funcional.

Não conclua que um header é obrigatório apenas porque o navegador o enviou. Em especial, headers `Sec-*`, client hints e cookies do navegador não pertencem ao manifesto.

### 4.3 Classifique valores dinâmicos

Use esta ordem:

1. Valor presente no HTML/JSON atual: extraia com `vars`/`extract_vars`.
2. Valor presente na URL final: use `from: page_url` e transforme.
3. Formulário HTML: use `extract_form_selector` quando todos os `input[name]` devem ser preservados.
4. Timestamp atual: `{{now_ms}}`.
5. MD5 do timestamp atual: `{{md5_now_ms}}`.
6. Token CAPTCHA: `{{captcha_token}}`, somente dentro de `captcha.submit`.

Nunca fixe nonce, token, ID de mídia, URL assinada ou timestamp observado no HAR.

### 4.4 Escolha a extração mais estável

Preferência recomendada:

1. JSON de endpoint ou JSON embutido.
2. JSON-LD.
3. IDs, atributos semânticos, nomes de formulário e URLs características.
4. Seletores CSS baseados em classes estáveis.
5. `labeled_value` para tabelas/linhas com rótulos.
6. Regex RE2 como último recurso para HTML.

Evite seletores dependentes de posição, hashes de classes de build e cadeias muito longas de descendentes. Use `fallback` quando duas variantes reais da página foram observadas. A profundidade máxima de fallback é 3.

## 5. Árvore de decisão do manifesto

### Busca

- A busca é uma única requisição GET ou POST de formulário e os resultados estão na resposta: use `search.request` e `search.results`. Para POST, declare `method: POST` e os parâmetros em `form`; os headers ficam em `provider.headers`.
- A página seguinte usa uma rota diferente: use `page_path`.
- O site não aceita `page=1`: use `omit_page_on_first: true`.
- Não há paginação: use `unpaginated: true`.
- HTTP 404 significa lista vazia, não falha: use `empty_on_404: true` apenas quando isso foi comprovado.
- Um campo ausente exige abrir cada resultado: use `search.enrich`, com `only_if_missing` e concorrência conservadora.
- A listagem vazia por console usa letras/categorias em vez de números: use `catalog_browse` com `query_param` e `values`.
- A listagem vazia por console possui uma rota própria de populares/recentes: use `catalog_browse.request`, `catalog_browse.results` e `max_pages`. Se a resposta AJAX contiver apenas linhas `<tr>`, declare `html_fragment: table_rows`.
- A URL de console do catálogo precisa apontar para outra rota estática no mesmo host: use `catalog_path`.
- O provider possui sua própria tabela completa de console → slug: use `console_search`.

`catalog_browse` e `console_search` não podem coexistir.

`catalog_path` e `catalog_browse` apenas ajustam uma associação já fornecida pelo catálogo definitivo. Eles não criam associações de console. Para um provider novo que precise aparecer nas páginas de console, declare `console_search`; se o fluxo também exigir paginação alfabética incompatível com `console_search`, registre essa limitação em vez de inventar uma combinação rejeitada pelo validador.

### Detalhes e downloads

- Os próprios resultados apontam para arquivos, sem página individual: use `details.fetch_page: false`, extrações `from: page_url` e `download_pipeline.initial_item`. Mantenha `details.request` com GET e `url: "{{game_url}}"`; essa URL será validada, sem baixar o arquivo como HTML. A verificação normal de disponibilidade continua ativa.
- Links finais já estão na página do jogo: use `details.downloads`.
- É preciso navegar, obter nonce, chamar AJAX, interpretar JSON ou preparar POST: use `details.download_pipeline`.
- A página intermediária substitui o documento do qual os itens serão extraídos: `page_steps` com `update_document: true`.
- Há vários arquivos repetidos: use `items`.
- Há apenas um arquivo: use `initial_item`.
- Um nonce/formulário vale para todos os itens: `before_resolve_steps`.
- A requisição varia por arquivo: `per_item_steps`.
- O download final é POST: declare o alvo e transporte com `set_download_url`, `set_probe_method: POST`, `set_form` e, se necessário, `set_probe_referer`.

Uma collection configura exatamente um modo: `selector`, `from_regex` ou `from_json`.

## 6. Modelo mínimo

Este modelo é ilustrativo. Substitua os valores somente com evidência do HAR e das respostas:

```yaml
schema_version: 1

provider:
  id: example_roms
  label: Example ROMs
  base_url: https://example.com
  domain: example.com
  # Opcional; true por padrão. Use false apenas para fontes stateless.
  session: true
  timeout_seconds: 15
  search_budget_seconds: 20
  headers:
    Accept: text/html,application/xhtml+xml
    Referer: https://example.com/
    User-Agent: Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/151.0 Safari/537.36
  presentation:
    palette: blue
    texture: grid

network:
  allowed_image_hosts: [example.com]
  allowed_download_hosts: [downloads.example.com]

search:
  request:
    method: GET
    path: /search
    query:
      q: "{{query}}"
      page: "{{page}}"
    omit_page_on_first: true
  results:
    selector: article.game
    url_must_contain: /game/
    max_items: 50
    fields:
      title:
        selector: h2 a
        from: text
        required: true
        transforms: [trim, collapse_whitespace]
      url:
        selector: h2 a
        from: attribute
        attribute: href
        required: true
        transforms: [absolute_url]
      icon:
        selector: img
        from: attribute
        attribute: src
        transforms: [absolute_url]
  pagination:
    next:
      selector: a.next
      from: attribute
      attribute: href
      transforms: [absolute_url]

details:
  request:
    method: GET
    url: "{{game_url}}"
  fields:
    name:
      selector: h1
      from: text
      required: true
      transforms: [trim, collapse_whitespace]
    description:
      selector: main .description
      from: paragraph_text
      transforms: [trim]
  downloads:
    selector: a.download
    max_items: 20
    fields:
      filename:
        from: text
        transforms: [trim, collapse_whitespace]
      download_url:
        from: attribute
        attribute: href
        transforms: [absolute_url]
```

## 7. Referência prática do formato

### `provider`

- `id`: `^[a-z][a-z0-9_]{1,31}$`, único.
- `label`: 1–80 caracteres.
- `base_url`: origem HTTPS sem userinfo, porta customizada, query ou fragment.
- `domain`: hostname exato de `base_url`.
- `session`: booleano opcional, `true` por padrão; controla a sessão genérica de cookies do provedor.
- `timeout_seconds`: 1–60, por requisição.
- `search_budget_seconds`: 1–120, orçamento total usado também por detalhes e resolução de download.
- `headers`: no máximo 32, apenas `Accept`, `Accept-Language`, `Cache-Control`, `Origin`, `Referer`, `User-Agent`, `X-Requested-With`.
- `presentation.palette`: `coral`, `orange`, `teal`, `gold`, `blue` ou `green`.
- `presentation.texture`: `dots` ou `grid`.
- `presentation.logo_url` (opcional): URL HTTPS absoluta da logo do provedor, com até 2048 bytes, sem credenciais ou porta personalizada. Pode apontar para um CDN. A interface carrega essa imagem diretamente; sem o campo, exibe o nome do provedor. Use uma URL comprovada pela captura ou fornecida pelo usuário.

Quando uma fonte usa mais de uma família válida de URL, declare todas com `search.results.url_must_contain_any` e, para filtragem por console, `console_url_templates`. Não converta linhas válidas rejeitadas por uma restrição de URL incompleta em resultado vazio.

### `network`

- Navegação, busca, detalhes e passos do pipeline permanecem no hostname exato do provider.
- Imagens e arquivos finais podem usar hosts declarados em `allowed_image_hosts` e `allowed_download_hosts`.
- Se uma allowlist for omitida, o runtime usa `provider.domain`.
- Use `allow_any_public_*_host: true` apenas quando o CDN é realmente dinâmico e não pode ser enumerado. HTTPS, DNS pinning e bloqueio de IP privado continuam ativos.
- Não use wildcard, IP literal, porta ou URL completa nas allowlists.

### `search.results.fields`

Campos possíveis:

- `title` e `url`: identidade do resultado; devem ser tratados como obrigatórios.
- `icon`.
- `console`.
- `size`.
- `downloads`: inteiro; termine com `parse_int`.

`max_items`: padrão 100, máximo 200.

### `details.fields`

Campos possíveis:

- `name` — marque `required: true`.
- `console` — plataforma/console extraído diretamente da página de detalhes (garante identificação do console mesmo em consultas diretas por código RO1/RO2 ou URL sem busca prévia).
- `description`.
- `release_date`.
- `reviews_count` — inteiro; termine com `parse_int`.
- `stars_rate` — float; termine com `parse_float`.
- `publisher`.
- `regions` — lista; `all: true` é permitido.
- `icon`.
- `screenshots` — lista; `all: true` é permitido.

### Downloads

Campos possíveis em `downloads`, `initial_item`, `items.fields` e `extract_fields`:

- `filename`.
- `type`.
- `size`.
- `download_url`.

`max_items`: padrão 50, máximo 50.

### Fontes de extração

| `from` | Uso |
|---|---|
| `text` | Texto normalizado do seletor |
| `paragraph_text` | Texto visível preservando parágrafos/quebras |
| `html` | HTML interno, apenas em campos textuais |
| `attribute` | Atributo indicado em `attribute` |
| `constant` | Constante textual não sensível em `value` |
| `var` | Variável já extraída, nome em `value` |
| `page_url` | URL final da resposta atual |
| `regex` | Regex RE2 sobre HTML/seleção, com `pattern` e `group` |
| `json_ld` | Caminho em JSON-LD |
| `json` | Caminho em resposta/objeto JSON |
| `labeled_value` | Linha identificada por rótulo e seletor de valor |

Filtros auxiliares: `section_heading`, `text_contains`, `exclude_contains`, `required`, `all` e `fallback`.

`all: true` só é válido para `regions` e `screenshots`.

### Transforms

Transforms simples:

```text
trim, collapse_whitespace, lowercase, uppercase, title_case,
strip_tags, url_unescape, base64_decode, strip_commas,
format_bytes, absolute_url, parse_int, parse_float
```

Transforms parametrizados:

```yaml
transforms:
  - regex:
      pattern: "/game/([0-9]+)"
      group: 1
  - replace:
      old: "-"
      new: " "
      count: -1
  - prefix:
      value: https://cdn.example.com/
  - suffix:
      value: .zip
  - map_values:
      gba: Game Boy Advance
      nds: Nintendo DS
```

Use no máximo 16 transforms. `parse_int` e `parse_float` devem ser o último transform e somente no tipo correspondente.

### Collections

HTML repetido:

```yaml
items:
  selector: tbody tr
  max_items: 20
  vars: {}
  fields: {}
```

IDs encontrados em script/HTML:

```yaml
items:
  from_regex:
    pattern: 'data-media-id=["'']([0-9]+)["'']'
    group: 1
    var_name: media_id
    dedupe: true
  max_items: 20
```

JSON embutido:

```yaml
items:
  from_json:
    pattern: '(?s)\bfiles\s*=\s*(\[.*?\])\s*;'
    group: 1
  vars:
    media_id:
      from: json
      json_path: id
      required: true
  fields:
    filename:
      from: json
      json_path: name
```

Regex é RE2: não use lookbehind, backreference ou recursos exclusivos de PCRE.

## 8. Templates permitidos

### Busca global

- `{{query}}`
- `{{page}}`

### `console_search`

- `{{query}}`
- `{{page}}`
- `{{console}}`

Em `console_search`, deve existir exatamente um parâmetro em `query` ou `form` cujo valor seja `{{query}}`; `{{page}}` pode aparecer no máximo uma vez no conjunto. `form` exige POST e usa encoding `application/x-www-form-urlencoded`. Os valores de `consoles[].canonical_name` devem usar os nomes canônicos do catálogo.

### Detalhes

`details.request.url` deve ser exatamente `{{game_url}}`.

### Pipeline

Os passos podem usar:

- `{{base_url}}` e `{{game_url}}`;
- variáveis extraídas em `details.vars`, `extract_vars` ou `items.vars`;
- `{{first_option_url}}` quando o primeiro item possui `option_url`;
- `{{now_ms}}` e `{{md5_now_ms}}`.

Variáveis devem seguir `^[a-z][a-z0-9_]{0,63}$`. Um placeholder desconhecido é expandido para vazio; portanto, comprove que a variável é produzida antes de consumi-la e proteja o passo com `if_present`.

### CAPTCHA

- `page_url`: `{{request_url}}` ou `{{response_url}}`.
- `submit.url`, `submit.form` e `submit.headers`: `{{base_url}}`, `{{request_url}}`, `{{response_url}}`, `{{captcha_token}}`.

## 9. Pipeline de download

Ordem de execução:

1. GET da página do jogo e extração de `details.vars`/`details.fields`. Com `fetch_page: false`, iniciar com documento vazio e a URL validada, sem o GET.
2. `page_steps`, sequenciais.
3. Coleta de `items` ou `initial_item` (expandindo variantes em `download_pipeline.formats`, quando declarado).
4. `before_resolve_steps`, sequenciais e compartilhados.
5. `per_item_steps`, concorrentes conforme `max_workers`.
6. Preparação do GET/POST final usado pelo serviço de download (anexando eventuais `query_param`/`form_param` do formato selecionado).

### Formatos disponíveis (`download_pipeline.formats`)

Quando a página oferece formatos selecionáveis para o mesmo arquivo (por exemplo, `<select id="dl_format">` com `.wua`/`.wux` ou `.rvz`/`.iso`), declare `download_pipeline.formats`:

- `selector`: seletor CSS das opções (ex.: `select#dl_format option`).
- `label` e `value`: `FieldSpec` para o rótulo do formato exibido (`WUA`, `WUX`) e o valor enviado na requisição (`0`, `1`).
- `exclude_values`: lista opcional de valores ignorados (ex.: `["-1", ""]`).
- `query_param` / `form_param` e `omit_param_values`: parâmetro injetado na URL/form final de cada variante (omitindo o valor padrão quando o site não o envia).
- `size_by_value` e `available_by_value`: mapas `valor -> FieldSpec` para ler tamanho e disponibilidade específicos de cada formato (tratando ausência, `"0"` ou `"false"` como indisponível).
- `replace_filename_extension`: quando `true`, ajusta a extensão exibida de `filename` para corresponder ao formato selecionado.

Cada grupo aceita até 8 passos. Requests de passo suportam GET ou POST `application/x-www-form-urlencoded`; não há body JSON arbitrário nem multipart.

Um passo pode usar:

- `if_present`: executa somente se uma variável existe e não está vazia.
- `if_missing`: executa se ao menos um dos campos/valores listados estiver ausente.
- `response_type: html|json`.
- `expect_json_true`: aplica as extrações do passo somente se o caminho JSON for booleano `true`.
- `extract_vars`: produz variáveis para passos seguintes.
- `extract_fields`: preenche campos do download.
- `extract_form_selector`: copia `input[name]` de um form.
- `update_document`: torna o HTML do passo a fonte dos itens seguintes.
- `set_download_url`, `set_probe_method`, `set_query`, `set_form`, `set_probe_referer`: descrevem a requisição final do arquivo. Em `per_item_steps`, `set_query` adiciona parâmetros à URL com encoding (preservando os demais parâmetros); `set_form` define o corpo POST. O serviço valida o alvo antes de disponibilizá-lo.

Falhas de passos intermediários são toleradas e o pipeline tenta continuar. Por isso, campos essenciais devem usar `required: true`, `if_present` e fallbacks apropriados; não dependa de uma falha silenciosa para controlar o fluxo.

`extract_form_selector` só pode ser usado em `before_resolve_steps` ou `per_item_steps`, não em `page_steps`. `expect_json_true` condiciona as extrações e alterações do passo atual; ele não encerra automaticamente os passos posteriores.

## 10. CAPTCHA Turnstile

O runtime atual suporta somente:

- `solver: 2captcha`;
- `type: turnstile`;
- submissão do token via POST form.

Exemplo:

```yaml
captcha:
  required: true
  solver: 2captcha
  type: turnstile
  # Use quando o HAR comprovar que a página de desafio usa um status específico.
  challenge_statuses: [404]
  page_url: "{{response_url}}"
  sitekey:
    selector: .cf-turnstile[data-sitekey]
    from: attribute
    attribute: data-sitekey
    required: true
    transforms: [trim]
  # Inclua action/data/page_data somente se a captura provar que o widget os exige.
  submit:
    method: POST
    url: "{{request_url}}"
    form:
      cf-turnstile-response: "{{captcha_token}}"
    headers:
      Origin: "{{base_url}}"
      Referer: "{{response_url}}"
```

Regras:

- A URL enviada ao solver deve ser a URL real na qual o desafio ocorreu.
- Se o desafio usar um status não-2xx intencional, declare-o em `challenge_statuses`; o interpretador tentará resolver o CAPTCHA antes da validação normal do status.
- `challenge_statuses` descreve somente a resposta que contém o widget. Se o mesmo status reaparecer depois da submissão, o token foi recusado e a resposta não deve ser tratada como sucesso.
- `user_agent` pertence à tarefa do resolvedor, não ao cliente HTTP do provedor. Declare-o somente quando o HAR/documentação comprovar que o desafio exige esse campo; ele nunca é herdado de `provider.headers`. Para widgets Turnstile standalone, normalmente deve ser omitido.
- Extraia o sitekey da resposta; não o fixe se ele puder variar.
- Reproduza `action`, `data` e `page_data` somente quando observados.
- Reproduza exatamente a URL e o nome do campo usados na submissão do token.
- A mesma sessão de cookies é preservada entre GET do desafio, submissão e redirect.
- Sem `challenge_statuses`, o comportamento legado procura o sitekey em qualquer status. Prefira declarar os status observados no HAR para não gastar resoluções em páginas de erro comuns.
- Um provider com `captcha.required: true` fica inoperante na UI até o usuário configurar a chave.
- Nunca coloque a chave em `.env`, HAR, YAML ou header enviado à fonte.

Se o site exigir hCaptcha, reCAPTCHA, execução de JavaScript, fingerprint de navegador ou outro solver, o fluxo não é representável no schema atual.

## 11. Peso das requisições e configuração recomendada

Calcule o custo antes de escolher workers:

```text
busca = 1 + quantidade_de_resultados_enriquecidos
detalhes = 1 + page_steps_com_request + before_steps_com_request
           + (quantidade_de_itens × per_item_steps_com_request)
download = nova execução de detalhes/pipeline + abertura do arquivo final
```

CAPTCHA acrescenta latência do serviço pago, submissão do token e redirects. Um desafio encontrado em requests concorrentes pode causar múltiplas resoluções pagas.

| Classe | Perfil | Configuração recomendada |
|---|---|---|
| Leve | Uma requisição de busca; detalhes e links na mesma página | `timeout_seconds: 10–15`, `search_budget_seconds: 15–20`; sem `enrich`; pipeline ausente ou `max_workers: 4` se o endpoint tolerar |
| Moderada | Uma página intermediária, AJAX simples ou enriquecimento condicional | timeout 15–30, budget 30–60, `max_workers: 2`; use `only_if_missing`; limite itens ao necessário |
| Pesada | Duas ou mais requests por item, respostas grandes, rate limit sensível | timeout 30–60, budget 60–120, `max_workers: 1`; evite enriquecimento; use no máximo 10–25 itens quando isso não omitir arquivos legítimos |
| CAPTCHA/paga | Turnstile ou qualquer request que possa disparar challenge | timeout 60, budget 120, `max_workers: 1`; sem enriquecimento por item; minimize requests e teste com um único item |

Regras de desempenho:

- Declare `max_workers` explicitamente. Quando omitido ou zero, o runtime usa o máximo: 6 no enriquecimento e 4 no pipeline.
- `search.enrich` pode multiplicar uma busca de 1 request por até 201 requests. Use `only_if_missing` e apenas para campos realmente necessários.
- `max_items` limita memória, custo e concorrência, mas não deve ocultar downloads legítimos sem justificativa.
- O body descomprimido de cada resposta tem limite de 8 MiB; 5 redirects são permitidos.
- O manifesto tem limite de 256 KiB; são aceitos no máximo 64 manifestos na pasta.
- Não existe configuração declarativa de atraso entre requests ou rate limit por segundo. `max_workers: 1` serializa, mas não cria pausa.
- Detalhes executam o pipeline e validam a disponibilidade antes de habilitar o download. No clique, o pipeline é executado novamente para renovar parâmetros temporários. Considere esse custo. Use `set_query` para parâmetros GET codificados na URL e `set_form` para o corpo POST; verifique se o JavaScript altera o método declarado pelo formulário.

## 12. Limitações que exigem parar

Não gere um YAML fingindo suporte quando o fluxo exige:

- JavaScript obrigatório para produzir os dados sem endpoint HTTP reproduzível;
- browser automation ou fingerprint específico;
- método diferente de GET/POST de formulário na busca, ou diferente de GET em detalhes;
- JSON body, GraphQL POST JSON, multipart upload ou WebSocket em pipeline;
- navegação intermediária para outro hostname;
- headers fora da allowlist, autenticação persistente ou login humano;
- CAPTCHA diferente de Turnstile via 2Captcha;
- derivação criptográfica diferente de `md5(now_ms)`;
- valor dinâmico que não aparece em nenhuma resposta anterior e não pode ser calculado pelo runtime;
- resposta individual maior que 8 MiB;
- necessidade de pausa/rate limit estrito entre chamadas.

Nesses casos, informe precisamente qual capacidade falta no interpretador e qual seria a menor extensão genérica necessária. Não proponha um adaptador específico do site sem autorização explícita.

## 13. Validação obrigatória

### Validação estática

```bash
cd api
go run ./cmd/providerlint -dir ./providers
```

Também valide o JSON Schema quando a ferramenta estiver disponível. O `providerlint` é a autoridade final porque executa o decoder e o validador do runtime.

### Testes funcionais mínimos

Teste separadamente:

1. busca com texto e caracteres que precisam de URL encoding;
2. página 1 e página 2, ou confirmação de `unpaginated`;
3. console com query;
4. console com query vazia;
5. detalhes com todos os campos essenciais;
6. lista de arquivos;
7. primeiro e último arquivo quando há múltiplos;
8. resolução final do download, incluindo método, form e referer;
9. redirects e hostname final;
10. challenge CAPTCHA, quando aplicável;
11. comportamento sem chave CAPTCHA;
12. HTML/JSON alternativo observado no HAR.

Se o HAR não incluir os bodies das respostas necessárias para busca, detalhes e download, ele não contém evidência suficiente para definir os seletores. Solicite uma nova captura com conteúdo de resposta ou fixtures HTML/JSON sanitizadas.

Use respostas salvas e sanitizadas em testes. Nunca faça o teste depender exclusivamente do site ao vivo.

### Critérios de aceite

- `providerlint` passa.
- Nenhum segredo do HAR aparece no diff.
- Não existe lógica específica do site em Go.
- Busca retorna apenas URLs seguras do domínio do provider.
- Campos obrigatórios não produzem itens vazios.
- URLs de imagem e download respeitam a política de hosts.
- Paginação não repete indefinidamente a primeira página.
- O número real de requests corresponde à classificação de peso.
- Um provider com CAPTCHA expõe todo o protocolo no YAML, exceto a chave do usuário.

## 14. Checklist final para a IA

Antes de responder, confirme:

- [ ] Li o schema e ao menos um provider semelhante.
- [ ] Modelei o grafo completo: busca → detalhes → lista → resolução → arquivo.
- [ ] Removi cookies, credenciais e tokens capturados.
- [ ] Extraí valores efêmeros em vez de fixá-los.
- [ ] Usei somente métodos, headers, placeholders e transforms suportados.
- [ ] Classifiquei o custo e defini workers explicitamente.
- [ ] Evitei `search.enrich` quando o custo não se justifica.
- [ ] Modelei query vazia e paginação por console.
- [ ] Declarei o Turnstile integralmente, se existir.
- [ ] Confirmei o método HTTP efetivo do download e mantive a validação de disponibilidade em detalhes.
- [ ] Validei com `providerlint`.
- [ ] Testei busca, detalhes e download com fixtures sanitizadas.
- [ ] Listei qualquer parte não comprovada pelo HAR.

Se qualquer item essencial não puder ser confirmado, entregue a análise e peça a captura ausente em vez de inventar um YAML aparentemente completo.

## 15. Prompt recomendado para trabalhos futuros

Use este texto junto do HAR sanitizado:

```text
Leia integralmente docs/providers/AI-HAR-TO-YAML.md, o JSON Schema e o exemplo normativo
em docs/providers/examples/example-roms.yaml. Analise o HAR como evidência, monte o grafo de
requisições e implemente a fonte exclusivamente como manifesto YAML compatível
com schema_version: 1.

Não crie adaptador Go específico. Não copie cookies, credenciais, tokens,
nonces ou URLs assinadas da captura; extraia valores efêmeros das respostas
anteriores. Classifique o peso do fluxo e escolha timeout, budget, max_items e
max_workers conforme o custo real. Se houver Turnstile, descreva integralmente
sitekey, page URL, campos do solver e submissão do token no bloco captcha, sem
incluir a chave da API.

Valide com providerlint e teste busca, query vazia, paginação, detalhes e
resolução do download usando fixtures sanitizadas. Se o HAR não provar uma
etapa ou exigir uma capacidade não suportada, não invente: informe a lacuna e
a menor extensão genérica necessária.
```
