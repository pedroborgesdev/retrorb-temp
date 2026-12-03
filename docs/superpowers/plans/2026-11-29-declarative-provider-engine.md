# Motor Declarativo de Provedores — Plano de Implementação

> **Para agentes de implementação:** SUB-SKILL OBRIGATÓRIA: use `superpowers:subagent-driven-development` (recomendado) ou `superpowers:executing-plans` para executar este plano tarefa por tarefa. Os passos usam caixas de seleção (`- [ ]`) para acompanhamento.

**Objetivo:** permitir que uma fonte simples de ROMs seja adicionada ao Retrorb por um arquivo YAML, sem escrever um novo scraper Go e sem recompilar backend ou frontend.

**Arquitetura:** um carregador estrito transforma manifests YAML em instâncias de `declarative.Provider`, que implementam os contratos atuais de `ports.Provider`. O motor usa `net/http` seguro, GoQuery, seletores CSS e um conjunto fechado de transformações; provedores com sessão, Turnstile, JavaScript ou múltiplas requisições continuam como adaptadores Go. O backend passa a publicar os provedores carregados e o frontend deixa de depender de uma enumeração compilada.

**Stack:** Go 1.27, `net/http`, `github.com/PuerkitoBio/goquery`, `gopkg.in/yaml.v3`, Gin, React, TypeScript, Zod, TanStack Query, testes Go e Vitest.

**Especificação:** este documento consolida a especificação e o plano executável em um único arquivo, conforme solicitado. As seções “Decisão”, “Contrato do manifest”, “Segurança” e “Critérios de aceite” são normativas.

## Restrições globais

- Preservar os contratos HTTP existentes de `/api/search`, `/api/game`, `/api/consoles`, `/api/download` e `/api/roms`.
- Preservar `ports.Provider`; o motor declarativo é uma nova implementação, não um caminho paralelo na camada de aplicação.
- Um manifest nunca executa Go, JavaScript, shell, templates arbitrários ou funções fornecidas pelo autor.
- Aceitar somente placeholders e transformações enumerados neste documento.
- Tratar YAML, HTML, cabeçalhos, URLs e respostas upstream como dados não confiáveis.
- Não permitir que secrets sejam escritos no manifest. Credenciais continuam em configuração de runtime e somente adaptadores Go podem solicitá-las.
- Usar HTTPS, limites de corpo/tempo/quantidade, validação de hostname e proteção contra SSRF em toda requisição declarativa.
- Carregar manifests no início do processo. Hot reload e atualização remota ficam fora do MVP.
- Falhar a inicialização de forma atômica se qualquer manifest configurado for inválido; nenhum subconjunto novo deve ser registrado.
- Manter provedores complexos atuais, especialmente Vimm, como implementações Go.
- Testes automatizados devem ser offline, determinísticos e baseados em fixtures HTML locais.

## Foco da revisão

- Placeholders em path/query não podem introduzir host, esquema, userinfo ou fragmento; as Tarefas 2 e 3 cobrem essas entradas.
- Redirect, DNS rebinding e host semelhante (`example.com.evil`) não podem escapar da allowlist; a Tarefa 3 testa esses casos.
- Seletor ausente, HTML malformado e conversão numérica inválida devem produzir campo `nil` ou erro de extração previsível, nunca panic; a Tarefa 4 cobre isso.
- Dois manifests com o mesmo ID, domínio incompatível ou console inexistente devem impedir a ativação do novo conjunto; as Tarefas 2 e 6 cobrem isso.
- Um provedor adicionado depois do build deve aparecer no frontend sem alterar o número de hooks React; a Tarefa 8 migra o fluxo para `useQueries`.

---

## 1. Contexto atual

O Retrorb já possui a fronteira correta para esta evolução:

- `api/internal/ports/provider.go` define o contrato comum de busca e detalhes;
- `api/internal/infrastructure/providers/registry.go` registra provedores em ordem determinística;
- `api/internal/application` consome apenas o registro e os contratos;
- `contexto/consoles-definitive.json` contém o catálogo canônico e os mapeamentos de fontes;
- `src/config/providers.ts` mantém uma lista estática de fontes no frontend.

O motor declarativo entra abaixo da camada de aplicação. Um manifest válido gera um objeto que se comporta como os provedores atuais. A única mudança pública aditiva é a descoberta de provedores por `GET /api/providers`.

## 2. Decisão arquitetural

### Opção escolhida: motor Go embutido e declarativo

Usar GoQuery sobre respostas obtidas por uma camada HTTP segura. O YAML declara requisições, seletores e transformações permitidas. Esta opção mantém uma única aplicação, reaproveita os tipos de domínio e evita criar uma segunda operação em Python.

### Alternativas consideradas

1. **Serviço externo como ToAPI ou Scrapit.** Facilita experimentação, mas adiciona deploy, observabilidade, autenticação e contrato de rede entre dois runtimes. Não foi escolhido para o Retrorb.
2. **Plugins binários ou scripts livres.** Oferecem maior poder, porém transformam manifests comunitários em execução de código e exigem sandbox real. Não fazem parte deste motor.
3. **Somente GoQuery dentro de cada provedor Go.** É simples no curto prazo, mas mantém recompilação, repetição e manutenção de um pacote por site. Continua válido como escape hatch para fluxos complexos.

### Regra de decisão por provedor

Use YAML quando busca, detalhes e downloads puderem ser descritos com requisições GET, seletores CSS e transformações puras. Use um adaptador Go quando houver qualquer um destes requisitos:

- Turnstile/CAPTCHA ou sessão autenticada;
- JavaScript necessário para gerar dados;
- tokens efêmeros ou cookies compartilhados entre etapas;
- POST/AJAX encadeado;
- assinatura criptográfica;
- lógica condicional que não caiba no conjunto fechado de transformações.

Vimm agora também usa o motor declarativo por meio de `api/providers/vimm.yaml`; seu Turnstile é descrito no bloco `captcha` e executado pelo resolvedor genérico.

## 3. Fluxo

```text
api/providers/*.yaml
        │
        ▼
Loader ──► validação estrutural ──► validação de segurança
        │                                  │
        └──────── erro atômico ◄───────────┘
                         │ válido
                         ▼
                declarative.Provider
                         │
               providers.Registry
                         │
       ┌─────────────────┼──────────────────┐
       ▼                 ▼                  ▼
  /api/search        /api/game        /api/providers
       │                 │                  │
       └──────── resultados normalizados ───┘
                         │
                    frontend
```

## 4. Estrutura de arquivos proposta

```text
api/
├── cmd/
│   ├── providerlint/main.go
│   └── server/main.go
├── providers/
│   ├── README.md
│   ├── schema/provider.schema.json
│   └── examples/example-roms.yaml
└── internal/
    ├── config/config.go
    ├── domain/provider.go
    ├── infrastructure/
    │   ├── catalog/file_repository.go
    │   └── providers/declarative/
    │       ├── manifest.go
    │       ├── loader.go
    │       ├── validator.go
    │       ├── template.go
    │       ├── request.go
    │       ├── extractor.go
    │       ├── transform.go
    │       ├── provider.go
    │       └── testdata/
    └── transport/http/handler/provider_handler.go

src/
├── api/providers.ts
├── hooks/useProviders.ts
├── config/providers.ts
└── types/contracts.ts
```

Cada arquivo do pacote declarativo tem uma responsabilidade. O loader lê arquivos; o validator aplica invariantes; o template expande valores; o request executa HTTP; o extractor lê HTML; o transform executa operações puras; o provider adapta tudo a `ports.Provider`.

## 5. Contrato do manifest YAML

### Exemplo normativo

```yaml
schema_version: 1

provider:
  id: example_roms
  label: Example ROMs
  base_url: https://example.com
  domain: example.com
  timeout_seconds: 20
  search_budget_seconds: 30
  headers:
    Accept: text/html,application/xhtml+xml
    Accept-Language: pt-BR,pt;q=0.9,en;q=0.8
  presentation:
    palette: blue
    texture: dots

network:
  allowed_image_hosts: [images.example.com]
  allowed_download_hosts: [downloads.example.com, cdn.example.com]

search:
  request:
    method: GET
    path: /search
    query:
      q: "{{query}}"
      page: "{{page}}"
  results:
    selector: .game-card
    max_items: 100
    fields:
      title:
        selector: .game-title
        from: text
        required: true
        transforms: [trim, collapse_whitespace]
      url:
        selector: a
        from: attribute
        attribute: href
        required: true
        transforms: [absolute_url]
      icon:
        selector: img
        from: attribute
        attribute: src
        transforms: [absolute_url]
      console:
        selector: .platform
        from: text
        transforms: [trim, collapse_whitespace]
      size:
        selector: .file-size
        from: text
        transforms: [trim, collapse_whitespace]
  pagination:
    next:
      selector: a.next-page
      from: attribute
      attribute: href

console_search:
  request:
    method: GET
    path: /roms/{{console}}
    query:
      q: "{{query}}"
      page: "{{page}}"
  consoles:
    - canonical_name: Game Boy Advance
      value: gba
    - canonical_name: Nintendo DS
      value: nds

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
      selector: .description
      from: text
      transforms: [trim, collapse_whitespace]
    publisher:
      selector: "[data-field='publisher']"
      from: text
      transforms: [trim]
    icon:
      selector: .cover img
      from: attribute
      attribute: src
      transforms: [absolute_url]
    screenshots:
      selector: .screenshots img
      from: attribute
      attribute: src
      all: true
      transforms: [absolute_url]
    reviews_count:
      selector: .reviews-count
      from: text
      transforms:
        - regex:
            pattern: "([0-9]+)"
            group: 1
        - parse_int
    stars_rate:
      selector: .rating
      from: attribute
      attribute: data-rating
      transforms: [parse_float]
  downloads:
    selector: .download-row
    max_items: 50
    fields:
      filename:
        selector: .filename
        from: text
        transforms: [trim]
      type:
        selector: .format
        from: text
        transforms: [trim]
      size:
        selector: .size
        from: text
        transforms: [trim]
      download_url:
        selector: a.download
        from: attribute
        attribute: href
        required: true
        transforms: [absolute_url]
```

### Campos fixos de saída

O manifest não cria um JSON arbitrário. Ele só preenche campos já existentes no domínio:

| Seção | Campos permitidos |
|---|---|
| `search.results.fields` | `title`, `url`, `icon`, `console`, `size`, `downloads` |
| `details.fields` | `name`, `description`, `release_date`, `reviews_count`, `stars_rate`, `publisher`, `regions`, `icon`, `screenshots` |
| `details.downloads.fields` | `filename`, `type`, `size`, `download_url` |

Campos desconhecidos causam erro de validação. Campos ausentes viram `nil`; coleções ausentes preservam a semântica atual do domínio.

### Fontes de extração

- `text`: texto descendente normalizado do nó;
- `html`: HTML interno, permitido apenas para um campo textual e sanitizado antes de uso;
- `attribute`: atributo nomeado em `attribute`;
- `constant`: valor literal em `value`, limitado a campos textuais não sensíveis.

`attribute` é obrigatório apenas quando `from: attribute`; `value` é obrigatório apenas quando `from: constant`. Combinações contraditórias são inválidas.

Semântica de `required`:

- em resultado de busca, descarta somente a linha inválida; se o seletor da coleção encontrou linhas e todas foram descartadas, `Search` retorna erro `extract_required_field`;
- em detalhes, a ausência de um campo required encerra `Details` com erro;
- em downloads, descarta a entrada inválida; se havia entradas no HTML e nenhuma permaneceu válida, `Details` retorna erro;
- zero nós para o seletor da coleção de busca significa resultado vazio válido.

Internamente os parsers retornam `(valor, error)`. Os métodos de rede `Search` e `Details` usam o modo estrito e propagam o erro. `ParseSearchResults`, exigido pelo contrato legado sem retorno de erro, usa o mesmo parser, preserva linhas válidas e retorna slice vazio quando houver apenas erro fatal; ele não é usado para ocultar erro dentro de `Search`.

### Placeholders permitidos

| Placeholder | Local permitido | Origem |
|---|---|---|
| `{{query}}` | path e valores de query de busca | texto da busca |
| `{{page}}` | path e valores de query de busca | inteiro positivo |
| `{{console}}` | path e valores de query de busca por console | valor declarado em `console_search.consoles` |
| `{{game_url}}` | somente `details.request.url` | URL de resultado já validada |

O expansor opera por componente de URL. Nunca faz substituição sobre uma URL completa seguida de `url.Parse`, pois isso permitiria que dados controlados alterassem esquema ou host.

### Transformações permitidas

- `trim`
- `collapse_whitespace`
- `lowercase`
- `uppercase`
- `absolute_url`
- `parse_int`
- `parse_float`
- `regex: {pattern, group}`
- `replace: {old, new, count}`
- `prefix: {value}`
- `suffix: {value}`

As transformações são aplicadas na ordem declarada. `parse_int` e `parse_float` só podem ser o último passo e apenas em campos numéricos. Regex usa RE2 do Go, com padrão de até 1.024 bytes.

## 6. Interfaces Go

As assinaturas abaixo são o contrato entre as tarefas:

```go
package declarative

type Loader struct {
    Dir string
}

func (l Loader) Load() ([]Manifest, error)
func Validate(manifest Manifest) error
func NewProvider(manifest Manifest, factory providers.HTTPClientFactory) (*Provider, error)

type ProviderSet struct {
    Providers []ports.Provider
    Definitions []domain.ProviderDefinition
    ConsoleMappings map[string][]domain.ConsoleProvider
}

func BuildSet(manifests []Manifest, factory providers.HTTPClientFactory) (ProviderSet, error)
```

`ProviderSet.Definitions` contém a apresentação dos provedores YAML. Os provedores
Go existentes recebem definições equivalentes no composition root e ambos os grupos
são entregues a um `providers.DefinitionRegistry`. Esse registro valida que existe
exatamente uma definição para cada `ports.Provider`, na mesma ordem, sem adicionar
campos visuais ao contrato de scraping.

`declarative.Provider` implementa:

- `ports.Provider`;
- `ports.ConsoleSearchRuleProvider`;
- `ports.CustomConsoleSearcher` de forma incondicional; sem `console_search`, o método retorna erro de recurso não configurado e nenhum mapping é publicado;
- `ports.ResultURLValidator`;
- `ports.DownloadHostPolicyProvider`.

Uma implementação Go não pode satisfazer uma interface opcional de forma condicional por instância. Por isso o MVP não declara métodos de `RomCodeSpecProvider`, `ProgressiveDetailsProvider` ou `CustomDownloadResolver`. Downloads declarativos são URLs diretas extraídas da página de detalhes.

### Descoberta pública

Adicionar o tipo:

```go
type ProviderDefinition struct {
    ID      string `json:"id"`
    Label   string `json:"label"`
    Domain  string `json:"domain"`
    Palette string `json:"palette"`
    Texture string `json:"texture"`
}
```

E o endpoint aditivo:

```http
GET /api/providers
```

```json
{
  "providers": [
    {
      "id": "example_roms",
      "label": "Example ROMs",
      "domain": "example.com",
      "palette": "blue",
      "texture": "dots"
    }
  ]
}
```

Ordem é a mesma do registro. IDs são únicos e estáveis. O endpoint não retorna headers, seletores, caminhos internos ou configuração sensível.

## 7. Validação e segurança

### Manifest

- tamanho máximo de 256 KiB por arquivo;
- extensão `.yaml` ou `.yml`, arquivo regular e sem seguir symlink;
- `schema_version` exatamente `1`;
- decoder YAML com campos desconhecidos rejeitados;
- ID em `^[a-z][a-z0-9_]{1,31}$`;
- label entre 1 e 80 caracteres;
- `base_url` HTTPS, sem userinfo, fragmento, porta customizada ou query;
- `domain` igual ao hostname normalizado de `base_url`;
- timeout entre 1 e 60 segundos;
- orçamento entre 1 e 120 segundos;
- no máximo 200 resultados, 50 downloads e 50 imagens por página;
- no máximo 16 transformações por campo e 64 KiB de valor intermediário por item;
- orçamento agregado máximo de 8 MiB de valores extraídos por documento;
- seletores CSS com até 512 bytes;
- headers em allowlist: `Accept`, `Accept-Language`, `Cache-Control`, `Referer` e `User-Agent`;
- rejeitar `Authorization`, `Cookie`, `Host`, `Origin`, `Content-Length`, `Connection` e qualquer header `Proxy-*` ou `Sec-*` fornecido pelo manifest;
- rejeitar aliases YAML, tags customizadas, múltiplos documentos e chaves duplicadas.

`network.allowed_image_hosts` e `network.allowed_download_hosts` são listas de hostnames, nunca URLs. Os valores são normalizados para minúsculas e ASCII/IDNA, não aceitam porta, wildcard ou IP literal e usam correspondência exata; subdomínios precisam ser listados individualmente. Se `allowed_image_hosts` for omitido, o default é `[provider.domain]`. Se `allowed_download_hosts` for omitido, o default também é `[provider.domain]`; uma lista vazia é válida apenas quando o manifest não declara extração de downloads.

### HTTP e SSRF

- resolver DNS antes de conectar e rejeitar loopback, link-local, multicast, redes privadas e faixas reservadas;
- fixar a conexão aos IPs validados para impedir DNS rebinding;
- enviar SNI e validar TLS contra o hostname original;
- aceitar no máximo cinco redirects, todos em HTTPS e em hosts explicitamente permitidos;
- manter `base_url` como host de navegação; hosts adicionais para imagens e downloads exigem allowlists separadas no manifest;
- limitar corpo HTML descomprimido a 8 MiB;
- rejeitar status fora de 2xx e redirects inesperados com erro tipado;
- respeitar cancelamento do `context.Context` e o menor deadline entre request e orçamento do provedor;
- nunca encaminhar headers sensíveis para outro host durante redirect.

### URLs extraídas

- resultados devem pertencer ao domínio de navegação;
- imagens só podem usar os hosts de `allowed_image_hosts`;
- downloads só podem usar `allowed_download_hosts`;
- exigir HTTPS, sem userinfo, fragmento, backslash, controles ou porta diferente de 443;
- normalizar URLs relativas contra a URL efetiva da página, não contra texto vindo do HTML;
- manter a validação final de download no `netsec.PinnedDownloader`.

O provider declarativo implementa `ports.DownloadHostPolicyProvider`, cujo método retorna a allowlist de downloads. `DownloadService` copia essa política para o novo campo `AllowedHosts` de `ports.OpenPinnedOptions`, e `PinnedDownloader` valida o host inicial e cada redirect contra ela. `AllowedHosts` vazio preserva o comportamento dos provedores Go existentes; para provedores declarativos ele nunca é vazio. Probes de download devem receber a mesma opção. A URL de imagem é validada durante a extração contra `allowed_image_hosts` e continua sujeita à proteção de IP/TLS do proxy.

Cada transformação deve recusar entrada ou saída acima de 64 KiB. `replace`, `prefix`, `suffix` e `regex` calculam ou verificam o limite antes de alocar a saída; uma cadeia de transformações não pode ser usada para amplificação de memória.

## 8. Catálogo e registro

O carregamento ocorre nesta ordem:

1. carregar e validar todos os manifests em ordem lexicográfica de nome de arquivo;
2. rejeitar IDs duplicados entre manifests e provedores Go;
3. construir todos os `declarative.Provider` sem mutar estado global;
4. combinar provedores Go e declarativos em uma única lista;
5. construir o `providers.Registry` uma vez;
6. sobrepor os mapeamentos `console_search.consoles` ao catálogo canônico;
7. validar se todo `canonical_name` existe exatamente uma vez;
8. somente então publicar registro e repositório para os serviços.

Adicionar `(*catalog.FileRepository).WithProviderMappings(...)` ou um construtor equivalente sem quebrar os construtores usados nos testes atuais. O catálogo base continua responsável pelos nomes, aliases e imagens dos consoles; o manifest declara apenas a relação fonte/console.

`BuildSet` compila cada par `canonical_name/value` em um `domain.ConsoleProvider`:

- `Name` recebe o ID do manifest e `ConsoleName` recebe `value`;
- `Consult.Method` é `GET`;
- `Consult.URL` é `base_url + path`, depois de expandir somente `{{console}}`;
- query params constantes e o valor de console entram em `Consult.Params`;
- a chave cujo valor é exatamente `{{query}}` gera `Consult.Search.Param` e não entra em `Params`;
- a chave cujo valor é exatamente `{{page}}` gera paginação `mode: query` e `page_param`; se ela não existir, `Search.Paginated` é `false` e o adaptador de compatibilidade usa `__page` como parâmetro reservado, que nunca é enviado pelo `CustomConsoleSearcher`;
- `console_search` exige exatamente um placeholder `{{query}}`; `{{page}}` é opcional e pode aparecer no máximo uma vez.

O overlay é imutável e aplicado dentro de cada `FileRepository.Load()` antes da validação final, para que todas as chamadas observem o mesmo catálogo combinado. Um canonical name ausente/ambíguo, dois mappings do mesmo provider no mesmo console ou colisão com um mapping já presente no JSON são erros fatais; o overlay nunca substitui silenciosamente configuração existente.

## 9. Configuração de runtime

Adicionar:

```env
# Diretório de manifests declarativos. O padrão funciona ao iniciar na raiz ou em api/.
PROVIDER_MANIFEST_DIR=api/providers
```

O resolvedor de caminho deve seguir o padrão já usado para `CONSOLE_CATALOG_PATH`. Nenhum secret é carregado desse diretório.

Em desenvolvimento, o default é `api/providers` a partir da raiz ou `providers` a partir de `api/`. Em uma distribuição Electron, o launcher cria/usa um diretório gravável `providers` dentro do `userData` da aplicação e passa seu caminho absoluto em `PROVIDER_MANIFEST_DIR` ao mesmo binário da API. Assim uma instalação pode receber um YAML e reiniciar sem substituir o binário Go nem o bundle do frontend. O diretório de instalação não é usado como destino gravável.

Adicionar o comando:

```bash
cd api
go run ./cmd/providerlint -dir ./providers
```

O comando valida todos os manifests, imprime um resumo sem conteúdo HTML e termina com código diferente de zero em qualquer erro. Ele não faz requisições de rede.

## 10. Frontend dinâmico

Hoje `Source` é uma união derivada de `PROVIDER_DEFINITIONS`, e `useCatalog` chama `useSourceSearch` dentro de um `.map()` sobre a lista estática. Para cumprir o requisito sem violar as regras de hooks:

1. trocar `Source` por `string` validado com `z.string().regex(/^[a-z][a-z0-9_]{1,31}$/)`;
2. manter definições visuais internas apenas como fallback durante bootstrap;
3. carregar `/api/providers` com `useProviders` antes de montar filtros e buscas;
4. substituir o loop de hooks por uma única chamada a `useQueries({queries})`;
5. derivar labels, domínios e tokens visuais da resposta validada;
6. usar marca textual quando não existir logo compilado;
7. reconciliar `enabledSources` persistido com a lista atual por ID, preservando escolhas do usuário;
8. validar sintaticamente `source` de URLs e dados salvos pelo padrão de ID; disponibilidade é verificada separadamente contra a lista carregada.

`palette` e `texture` continuam enums fechados para impedir CSS arbitrário vindo de manifests.

Para preservar paginação independente, `useCatalog` mantém
`pageCountBySource: Record<Source, number>` e monta uma lista plana de queries para
cada par `(source, page)` entre `1` e o contador da fonte. O resultado de
`useQueries` é agrupado por fonte, deduplicado por URL e expõe a mesma visão hoje
consumida pela tela. Pedir a próxima página incrementa somente o contador daquela
fonte. Assim há apenas um hook React, embora a quantidade de fontes e páginas varie.

A hidratação nunca apaga biblioteca, histórico ou downloads de uma fonte ausente. Itens com ID sintaticamente válido continuam armazenados e são exibidos como “fonte indisponível”; somente novas operações de rede exigem que o ID esteja no registro descoberto. Preferências não são regravadas até `/api/providers` terminar com sucesso, evitando interpretar falha de descoberta como remoção de todas as fontes.

## 11. Observabilidade e erros

Logs estruturados devem incluir `provider`, `operation`, `manifest_file`, `url_host`, `status`, `duration_ms` e a categoria do erro. Não registrar query completa quando ela puder conter dados sensíveis, corpo HTML, cookies, headers, URLs de download com tokens ou secrets.

Categorias mínimas:

- `manifest_decode`
- `manifest_validation`
- `request_build`
- `upstream_network`
- `upstream_status`
- `extract_required_field`
- `transform`
- `unsafe_url`

Erros enviados ao frontend preservam o formato e as mensagens genéricas já produzidas pelos serviços de aplicação.

## 12. Estratégia de testes

- **Schema:** manifests válidos e cada classe de manifest inválido.
- **Templates:** encoding de query, page e console; tentativas de alterar host/esquema.
- **Extração:** fixtures completas, campos ausentes, HTML truncado, atributos malformados e listas vazias.
- **Transformações:** testes de tabela para todas as combinações aceitas e erros de tipo.
- **Segurança:** SSRF, redirects, userinfo, portas, caracteres de controle, host suffix e DNS rebinding com resolver falso.
- **Contrato:** `declarative.Provider` executando `Search`, `Details`, console search e paginação contra `httptest.Server` TLS.
- **Integração:** registro misto de provedores Go e YAML, catálogo mesclado e endpoints HTTP.
- **Frontend:** descoberta, reconciliação de preferências, Zod dinâmico e quantidade variável de fontes sem violar hooks.
- **Golden:** saída JSON normalizada de ao menos um manifest/fixture de exemplo.

Testes live contra sites reais não entram na suíte. Uma ferramenta manual poderá ser criada depois, com opt-in explícito.

## 13. Plano de implementação

### Tarefa 1: Tipos do manifest e dependências

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/manifest.go`
- Criar: `api/internal/infrastructure/providers/declarative/manifest_test.go`
- Modificar: `api/go.mod`
- Modificar: `api/go.sum`

**Produz:** tipos `Manifest`, `ProviderSpec`, `NetworkSpec`, `RequestSpec`, `CollectionSpec`, `FieldSpec`, `TransformSpec`, `ConsoleSpec` e `PresentationSpec` com tags YAML explícitas.

- [ ] Escrever testes que decodificam o exemplo normativo e rejeitam campos desconhecidos, múltiplos documentos, chaves duplicadas, aliases e tags customizadas.
- [ ] Executar `cd api && go test ./internal/infrastructure/providers/declarative -run TestManifestDecode`; confirmar falha pela ausência dos tipos.
- [ ] Adicionar GoQuery e `yaml.v3` como dependências diretas e implementar somente os tipos/decoder estrito.
- [ ] Reexecutar o teste e confirmar `PASS`.

### Tarefa 2: Validação semântica e loader atômico

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/validator.go`
- Criar: `api/internal/infrastructure/providers/declarative/loader.go`
- Criar: `api/internal/infrastructure/providers/declarative/loader_test.go`

**Produz:** `func Validate(Manifest) error` e `func (Loader) Load() ([]Manifest, error)`.

- [ ] Criar testes de tabela para todos os limites da seção 7, IDs duplicados e ordenação lexicográfica.
- [ ] Criar testes com symlink, arquivo grande, extensão errada e um arquivo inválido entre dois válidos; a carga inteira deve falhar.
- [ ] Confirmar que o loader lê apenas `.yaml/.yml` diretamente no diretório configurado, sem percorrer `examples/` ou `schema/`.
- [ ] Executar os testes focados e confirmar falha.
- [ ] Implementar validação e carga sem rede, acumulando erros com nome de arquivo e sem imprimir conteúdo.
- [ ] Executar `cd api && go test -race ./internal/infrastructure/providers/declarative`.

### Tarefa 3: Templates de request e cliente HTTP seguro

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/template.go`
- Criar: `api/internal/infrastructure/providers/declarative/request.go`
- Criar: `api/internal/infrastructure/providers/declarative/request_test.go`
- Modificar: `api/internal/ports/httpclient.go`
- Modificar: `api/internal/ports/provider.go`
- Modificar: `api/internal/application/download_service.go`
- Modificar ou extrair: `api/internal/infrastructure/netsec/pinned_client.go`
- Modificar: `api/internal/infrastructure/netsec/pinned_client_test.go`

**Produz:** expansor por componente e executor HTTP que retorna URL final, headers clonados e corpo limitado.

- [ ] Testar encoding de `query`, `page` e `console`, rejeição de placeholder desconhecido e uso inválido de `game_url`.
- [ ] Testar hosts privados, DNS rebinding, redirects entre hosts, header stripping, limite de corpo, timeout e cancelamento.
- [ ] Testar que `AllowedHosts` aceita somente match exato no hop inicial e em cada redirect, que probes recebem a mesma política e que opção vazia preserva provedores Go existentes.
- [ ] Executar testes e confirmar falha.
- [ ] Extrair do downloader as primitivas de validação/pinning que possam ser reutilizadas sem alterar seu comportamento público.
- [ ] Implementar o request builder com `url.URL`/`url.Values`, nunca concatenação de URL completa.
- [ ] Executar `cd api && go test -race ./internal/infrastructure/netsec ./internal/infrastructure/providers/declarative`.

### Tarefa 4: Extração e transformações

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/extractor.go`
- Criar: `api/internal/infrastructure/providers/declarative/transform.go`
- Criar: `api/internal/infrastructure/providers/declarative/extractor_test.go`
- Criar: `api/internal/infrastructure/providers/declarative/testdata/search.html`
- Criar: `api/internal/infrastructure/providers/declarative/testdata/details.html`

**Produz:** funções tipadas para extrair `[]domain.SearchResult`, `domain.GameDetails`, downloads e estado de paginação.

- [ ] Escrever testes golden para o exemplo completo.
- [ ] Cobrir seletor ausente, required ausente, HTML truncado, lista limitada, URL insegura, regex sem match, inteiro/float inválido e ordem das transformações.
- [ ] Cobrir mais de 16 transforms, valor intermediário acima de 64 KiB, amplificação por `replace` e orçamento agregado acima de 8 MiB, falhando antes da alocação excessiva.
- [ ] Executar testes e confirmar falha.
- [ ] Implementar extração com GoQuery e conversão explícita por campo de domínio.
- [ ] Executar os testes com `-race` e confirmar `PASS`.

### Tarefa 5: Implementação de `ports.Provider`

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/provider.go`
- Criar: `api/internal/infrastructure/providers/declarative/provider_test.go`

**Produz:** `NewProvider`, `BuildSet` e uma implementação completa do contrato base.

- [ ] Escrever testes de interface, `Search`, `Details`, `ParseSearchResults`, `HasNextPage`, no-op seguro de `EnrichConsoleResults`, console search e validação de result URL.
- [ ] Usar servidor TLS local e cliente/resolver injetável; nenhum teste acessa a internet.
- [ ] Executar testes e confirmar falha.
- [ ] Implementar o mínimo necessário usando os componentes das Tarefas 1–4.
- [ ] Executar `cd api && go test -race ./internal/infrastructure/providers/...`.

### Tarefa 6: Integração com catálogo, configuração e composição

**Arquivos:**

- Modificar: `api/internal/config/config.go`
- Modificar: `api/internal/config/config_test.go`
- Modificar: `api/internal/infrastructure/catalog/file_repository.go`
- Modificar: `api/internal/infrastructure/catalog/file_repository_test.go`
- Modificar: `api/cmd/server/main.go`
- Criar: `api/providers/examples/example-roms.yaml`

**Produz:** `Config.ProviderManifestDir`, mesclagem de console mappings e registro conjunto.

- [ ] Testar resolução do diretório ao iniciar na raiz e em `api/`.
- [ ] Testar catálogo com mapping declarativo válido, console inexistente, duplicata e colisão com provedor Go.
- [ ] Testar a compilação exata de `console_search` para `domain.ConsoleProvider`, inclusive `{{query}}`, `{{page}}`, constantes, paginação ausente e aplicação do overlay em cargas repetidas.
- [ ] Testar que falha de qualquer manifest impede construção do conjunto inteiro.
- [ ] Implementar carregamento antes da criação do registry e manter ordem determinística: provedores Go existentes, depois manifests por nome de arquivo.
- [ ] Executar `cd api && go test -race ./internal/config ./internal/infrastructure/catalog ./cmd/server`.

### Tarefa 7: Descoberta por API

**Arquivos:**

- Criar: `api/internal/domain/provider.go`
- Criar ou modificar: `api/internal/ports/service.go`
- Criar: `api/internal/application/provider_service.go`
- Criar: `api/internal/infrastructure/providers/definitions.go`
- Criar: `api/internal/infrastructure/providers/definitions_test.go`
- Criar: `api/internal/transport/http/handler/provider_handler.go`
- Modificar: `api/internal/transport/http/router.go`
- Modificar: `api/internal/transport/http/router_test.go`

**Produz:** `GET /api/providers` com o envelope definido na seção 6.

- [ ] Escrever teste HTTP para ordem, campos, content type e ausência de configuração interna.
- [ ] Escrever teste de composição que combina definições estáticas dos provedores Go com definições YAML, rejeitando definição ausente, extra ou duplicada.
- [ ] Executar o teste e confirmar `404`.
- [ ] Implementar `providers.DefinitionRegistry`, serviço e handler somente de leitura.
- [ ] Executar `cd api && go test -race ./internal/application ./internal/transport/http/...`.

### Tarefa 8: Frontend com fontes dinâmicas

**Arquivos:**

- Criar: `src/api/providers.ts`
- Criar: `src/hooks/useProviders.ts`
- Modificar: `src/config/providers.ts`
- Modificar: `src/types/contracts.ts`
- Modificar: `src/hooks/useCatalog.ts`
- Modificar: `src/store/useLibrary.ts`
- Modificar os componentes que indexam mapas de fonte
- Criar ou modificar testes correspondentes em `src/**/*.test.ts(x)`

**Produz:** descoberta, tipagem segura de IDs em runtime, visual fallback e buscas com cardinalidade dinâmica.

- [ ] Escrever testes para resposta válida/inválida, nova fonte desconhecida em build, preferências antigas, fonte removida e fallback visual.
- [ ] Testar que biblioteca/histórico de fonte removida são preservados como indisponíveis e que falha em `/api/providers` não regrava preferências.
- [ ] Escrever um teste de hook que muda de quatro para cinco fontes sem alterar ordem de hooks ou perder cache.
- [ ] Testar paginação independente: avançar a fonte A cria a query `(A, 2)` sem refazer ou avançar a fonte B.
- [ ] Executar `npm test -- src/config/providers.test.ts src/hooks/useCatalog.test.tsx src/store/useLibrary.test.ts` e confirmar falha.
- [ ] Migrar `Source`/schemas e substituir o `.map(useSourceSearch)` por uma única chamada a `useQueries`, indexada pelos pares `(source, page)`.
- [ ] Executar `npm test` e `npm run build`.

### Tarefa 9: Linter, schema e documentação de autoria

**Arquivos:**

- Criar: `api/cmd/providerlint/main.go`
- Criar: `api/cmd/providerlint/main_test.go`
- Criar: `api/providers/schema/provider.schema.json`
- Criar: `api/providers/README.md`

**Produz:** validação offline e documentação para autores comunitários.

- [ ] Testar exit code zero para diretório válido e não zero para arquivo inválido, sem rede.
- [ ] Documentar todos os campos, limites, transformações, exemplos e quando criar adaptador Go.
- [ ] Validar que o JSON Schema aceita o exemplo e rejeita chaves desconhecidas.
- [ ] Executar `cd api && go test ./cmd/providerlint && go run ./cmd/providerlint -dir ./providers`.

### Tarefa 10: Piloto controlado, prova sem recompilação e verificação final

**Arquivos:**

- Criar: `api/internal/infrastructure/providers/declarative/testdata/pilot/provider.yaml`
- Criar: `api/internal/infrastructure/providers/declarative/testdata/pilot/search.html`
- Criar: `api/internal/infrastructure/providers/declarative/testdata/pilot/details.html`
- Criar: `api/internal/integration/declarative_provider_test.go`
- Criar: `scripts/provider-runtime.e2e.mjs`

**Produz:** prova end-to-end do motor contra um site TLS controlado e prova de que os mesmos artefatos compilados descobrem um novo manifest após restart.

- [ ] Servir as fixtures por `httptest.Server` TLS com busca, detalhes, imagem, download e paginação e criar teste de contrato da saída normalizada.
- [ ] Compilar uma vez o binário da API e o bundle frontend em diretório temporário de teste.
- [ ] Iniciar o binário sem o piloto, registrar a lista de provedores e encerrá-lo; depois copiar o manifest para o diretório externo e reiniciar exatamente o mesmo binário.
- [ ] Verificar com os mesmos artefatos que o novo ID aparece em `/api/providers`, `/api/consoles` e na interface. Busca, detalhes e preparação de download são exercitados no teste TLS injetável, sem criar bypass de SSRF no binário de produção.
- [ ] Auditar provedores atuais apenas para documentar elegibilidade. RomsFun, RomsPure, RomsGames, WowRoms e Vimm possuem hoje etapas especiais; não remover funcionalidades nem forçar migração para cumprir o piloto.
- [ ] Migrar um provedor de produção somente em trabalho posterior, quando existir um candidato integralmente compatível com o schema v1.
- [ ] Executar `cd api && go test -race ./...`.
- [ ] Executar `npm test && npm run build`.
- [ ] Executar `git diff --check`.

## 14. Critérios de aceite

O MVP está concluído quando:

- adicionar um YAML válido ao diretório configurado e reiniciar a API registra a nova fonte sem alterar código Go ou TypeScript;
- o teste de distribuição usa o mesmo binário Go e o mesmo bundle frontend antes e depois de adicionar o YAML;
- a fonte aparece em `/api/providers`, `/api/consoles`, busca, detalhes e frontend;
- busca global, busca por console, paginação, detalhes e downloads diretos funcionam pelas mesmas respostas públicas atuais;
- manifest inválido, duplicado ou inseguro impede ativação e apresenta erro preciso com arquivo/campo;
- nenhuma URL declarativa consegue alcançar rede privada ou escapar de hosts permitidos;
- nenhum secret aparece em YAML, logs ou respostas;
- os provedores Go existentes continuam funcionando sem alteração de contrato;
- Vimm continua no adaptador Go e não é forçado ao motor declarativo;
- toda a suíte Go passa com `-race`, e testes/build do frontend passam;
- `providerlint` valida todos os manifests sem fazer rede.

## 15. Fora do MVP

- hot reload por file watcher;
- download/atualização remota de manifests;
- assinatura e distribuição de um repositório comunitário;
- navegador headless;
- JavaScript, Lua, WASM ou expressões arbitrárias;
- autenticação, CAPTCHA e login declarativos;
- POST/AJAX multi-etapas;
- editor visual de seletores;
- inferência automática de schema por IA.

Esses itens só devem ser avaliados depois que o piloto controlado estiver estável e houver um provedor real elegível para migração sem perda funcional.

## 16. Evolução compatível

`schema_version: 1` é um contrato. Campos novos podem ser adicionados apenas como opcionais. Mudança de semântica, remoção ou novo comportamento inseguro exige `schema_version: 2` e migração explícita. O loader não deve tentar adivinhar ou corrigir manifests antigos silenciosamente.

Para distribuição remota futura, exigir antes: assinatura de artefatos, revisão/allowlist de domínio, atualização atômica, rollback para o último conjunto válido, cache local e trilha de auditoria.

