<div align="center">
  <img src="src/assets/brand/retrorb-extended.png" alt="RetroOrb" width="340" />

  <h3>Seu universo retrô com experiência de console.</h3>

  <p>
    Descubra clássicos em múltiplas fontes, enriqueça sua coleção com artes do LaunchBox e descrições por IA local, e jogue direto no RetroArch — tudo em uma interface moderna para desktop e web.
  </p>

  <p>
    <img src="https://img.shields.io/badge/vers%C3%A3o-0.1.0-FF7A2F?style=flat-square" alt="Versão 0.1.0" />
    <img src="https://img.shields.io/badge/plataforma-Linux%20%7C%20Windows-19D8BD?style=flat-square" alt="Linux e Windows" />
    <img src="https://img.shields.io/badge/stack-Electron%20%C2%B7%20React%20%C2%B7%20Go-26282B?style=flat-square" alt="Electron, React e Go" />
    <img src="https://img.shields.io/badge/IA%20Local-SmolLM2%20(CPU)-0EA5E9?style=flat-square" alt="IA Local SmolLM2" />
  </p>

  <p>
    <a href="#destaques-do-produto">Destaques</a> ·
    <a href="#amostragem-do-produto">Amostragem</a> ·
    <a href="#vis%C3%A3o-t%C3%A9cnica">Visão Técnica</a> ·
    <a href="#como-executar">Como Executar</a> ·
    <a href="#empacotamento-e-testes">Build &amp; Testes</a>
  </p>

  <br />

  <img src="docs/screenshots/home.png" alt="Tela inicial do RetroOrb exibindo o painel principal e o carrossel de consoles" width="100%" />
</div>

---

## Destaques do Produto

O **RetroOrb** foi desenhado para transformar a organização e a descoberta de jogos clássicos em uma experiência fluida, visual e coesa — com estética em vidro fosco escuro e conforto de uso tanto na mesa quanto na TV.

- **Experiência de Console:** Interface em vidro escuro fosco, papéis de parede atmosféricos, acento de cor dinâmico extraído da capa de cada jogo, escala ajustável e navegação intuitiva.
- **Busca Unificada & Agrupamento Inteligente:** Consulte múltiplas fontes simultaneamente em um único campo de busca (ou cole um código portátil `RO1-...`), com consolidação automática de títulos repetidos por similaridade.
- **Artes e Metadados LaunchBox:** Capas 3D, *clear logos*, capturas de tela, planos de fundo, avaliações, gêneros e ficha técnica integrados ao catálogo e à sua coleção.
- **Descrições com IA Local (ou API):** Geração de sinopses e destaques de jogabilidade no idioma selecionado usando **SmolLM2** rodando localmente na CPU, com opção de alternar para modelos da **Hugging Face**.
- **RetroArch Integrado:** Instalação e gerenciamento do runtime do RetroArch, núcleos por plataforma, firmwares/BIOS e perfis com *saves* isolados — clique em **Jogar** e vá direto para o jogo.
- **Downloads Nativos e Segurança:** Gerenciador integrado com fila, retomada de transferência, cache local em disco e verificação opcional por antivírus (**ClamAV**).
- **Multi-idioma e Personalizável:** Suporte completo a **Português (Brasil)**, **English**, **Español** e **Deutsch**, temas escuro/claro, cores de destaque e provedores configuráveis via YAML.

---

## Amostragem do Produto

> Capturas reais da aplicação em execução com uma biblioteca de demonstração.

### Exploração unificada por múltiplas fontes
Pesquise em todos os provedores configurados ao mesmo tempo, filtre por plataforma, ordene por popularidade e visualize resultados agrupados com contagem de fontes e dados do LaunchBox.

<img src="docs/screenshots/explore.png" alt="Tela Explorar do RetroOrb mostrando busca agrupada com múltiplos provedores e capas reais" width="100%" />

### Página do jogo com foco visual
Capa 3D, *clear logo*, plano de fundo temático, galeria de capturas de tela, ficha técnica completa, seletor entre descrição original/LaunchBox e resumo aprimorado por IA, além da lista unificada de arquivos para download.

<img src="docs/screenshots/game-details.png" alt="Tela de detalhes de jogo exibindo caixa 3D, logo, capturas de tela, ficha técnica e ações" width="100%" />

### Biblioteca pessoal pronta para jogar
Acesse sua coleção instalada com busca instantânea, filtro por console, verificação de integridade, histórico de descrição por IA e inicialização direta via RetroArch.

<img src="docs/screenshots/library.png" alt="Tela da Biblioteca exibindo lista de jogos instalados, descrição gerada por IA local e botão Jogar" width="100%" />

### Emulação integrada e personalização completa

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/screenshots/retroarch.png" alt="Gerenciador integrado do RetroArch e núcleos instalados" width="100%" />
      <p align="center"><strong>Central RetroArch</strong><br /><sub>Status do runtime, núcleos por console, espaço em disco e atualizações em um só lugar.</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/screenshots/settings.png" alt="Tela de Configurações do RetroOrb" width="100%" />
      <p align="center"><strong>Configurações</strong><br /><sub>Tema, escala da interface, idiomas, provedores YAML, IA local e recursos opcionais.</sub></p>
    </td>
  </tr>
</table>

---

## Visão Técnica

O RetroOrb separa interface, empacotamento desktop e operações de rede/sistema em três camadas:

```text
src/         Frontend em React 19 + TypeScript + Tailwind CSS (Vite)
  ↓
electron/    Shell desktop Electron (IPC, janela nativa e downloads gerenciados)
  ↓
api/         Servidor HTTP local em Go (provedores YAML, LaunchBox SQLite, cache, ClamAV, RetroArch e llama.cpp)
```

- **Provedores extensíveis sem recompilar:** novas fontes são descritas declarativamente em arquivos `.yaml` carregados em tempo de execução pela API Go.
- **Segurança no cliente e no servidor:** validação de contratos com **Zod**, CSP restrita no Electron e proteção SSRF / pinagem de hosts na API.
- **Documentação específica:**
  - IA local e API: [docs/ai/README.md](docs/ai/README.md)
  - Provedores declarativos: [docs/providers/](docs/providers/)

---

## Como Executar

### Pré-requisitos

- **Node.js** `22.12+`
- **Go** `1.24+`
- **Python** `3.10+` com `Pillow` *(opcional, usado apenas para regenerar os pacotes de ícones via `npm run icons`)*

### Instalação e desenvolvimento

```bash
npm install
npm run dev
```

O comando `npm run dev` compila/sobe a API Go local e inicia o servidor Vite em **http://127.0.0.1:5173**.

Para abrir diretamente na janela desktop do Electron durante o desenvolvimento:

```bash
npm run dev:desktop
```

Se a porta padrão `5000` da API já estiver em uso, copie `.env.example` para `.env` e ajuste `API_PORT` (ou rode `API_PORT=5050 npm run dev`).

---

## Empacotamento e Testes

### Build de produção e instaladores

```bash
npm run build        # Compila API Go, gera ícones, transpila TS/Vite e Electron
npm run dist:linux   # Gera AppImage e pacote .deb (x64) em release/
npm run dist:win     # Gera instalador Windows NSIS (x64) em release/
```

### Suítes de teste

```bash
npm test             # Testes unitários e de componentes (Vitest)
npm run test:api     # Testes da API e motor declarativo em Go (go test -race)
npm run test:e2e     # Testes end-to-end de interface (Playwright)
```

---

## Estrutura do Repositório

```text
.
├── src/            # Interface React, páginas, hooks, i18n, temas e clientes da API
├── electron/       # Processo principal Electron, preload isolado e gerenciador de downloads
├── api/            # Backend em Go (catálogo, LaunchBox, emulação, antivírus e IA local)
├── data/           # Catálogo canônico de consoles (consoles-definitive.json)
├── docs/           # Capturas de tela e guias técnicos (IA e provedores)
├── public/icons/   # Ícones gerados para Web, Linux (.png), Windows (.ico) e macOS (.icns)
├── scripts/        # Scripts de build, geração de ícones e execução desktop/API
└── tests/          # Testes end-to-end (Playwright)
```

---

## Aviso

O **RetroOrb** é um organizador e launcher de jogos retrô. O aplicativo **não inclui, hospeda ou distribui ROMs, imagens de disco ou arquivos de BIOS**. Utilize apenas mídias e backups obtidos legalmente e compatíveis com sua legislação local.
