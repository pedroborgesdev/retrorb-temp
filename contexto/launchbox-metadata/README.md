# LaunchBox Metadata Explorer (Go + Gin + SQLite)

API HTTP independente em Go + Gin + SQLite (com FTS5) criada em `contexto/launchbox-metadata/` para explorar e validar a base oficial de metadados do **LaunchBox Games Database** (`https://gamesdb.launchbox-app.com/Metadata.zip`).

## Estrutura de dados inspecionada do LaunchBox

- `Metadata.xml`: `<Game>`, `<GameAlternateName>`, `<GameImage>`, `<Platform>`, `<PlatformAlternateName>`, `<Emulator>`, `<EmulatorPlatform>`
- `Mame.xml`: `<MameFile>`, `<ControllerSupport>`, `<MameListItem>`
- `Files.xml`: `<File>`
- CDN oficial de imagens: `https://images.launchbox-app.com/<FileName>`

## Como executar

```bash
cd contexto/launchbox-metadata

# 1. (Opcional) Apenas baixar/extrair/importar para ./data/launchbox.db e sair
go run ./cmd/server -import-only

# 2. Subir o servidor HTTP (importa automaticamente caso ./data/launchbox.db ainda não exista)
go run ./cmd/server -addr :8090 -data-dir ./data
```

Variáveis de ambiente opcionais:
- `LAUNCHBOX_ADDR` (padrão `:8090`)
- `LAUNCHBOX_DATA_DIR` (padrão `./data`)

## Endpoints

- `GET /api/health` — status da API
- `GET /api/games` — pesquisa combinada com FTS5, busca exata/parcial, nomes alternativos, insensibilidade a acentos/maiúsculas e fallback fuzzy (`q`, `platform`, `region`, `year`, `developer`, `publisher`, `genre`, `esrb`, `min_rating`, `max_players`, `min_players`, `cooperative`, `release_type`, `database_id`, `limit`, `page`)
- `GET /api/games/:id` — detalhes completos de um jogo pelo `DatabaseID` do LaunchBox
- `GET /api/games/:id/images` — imagens do jogo organizadas por tipo e lista plana (filtros opcionais `?type=` e `?region=`)
- `GET /api/platforms` — plataformas disponíveis com metadados técnicos, nomes alternativos e contagem de jogos
- `GET /api/genres` — gêneros disponíveis ordenados por quantidade de jogos
- `GET /api/filters` — valores disponíveis para filtros (`platforms`, `genres`, `esrb_ratings`, `release_types`, `regions`, `image_types`, `min_year`, `max_year`, `max_players`)
- `GET /api/stats` — estatísticas da base, tamanhos dos arquivos, tempos de download/importação, latência das pesquisas e uso de memória Go
- `POST /api/metadata/refresh` — atualiza manualmente os metadados (`?download=true` para baixar novo `Metadata.zip`, `?download=false` para reimportar do ZIP local)

## Testes unitários

```bash
cd contexto/launchbox-metadata && go test -race ./...
```
