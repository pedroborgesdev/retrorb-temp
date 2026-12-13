# Descrições por IA

Em **Configurações → IA**, escolha **IA local** (padrão) ou **API · Hugging Face**.
A chave e o modelo da API são preservados ao alternar. Uma falha local nunca envia
o texto automaticamente para uma API externa.

Na primeira utilização local, **Instalar IA local** baixa o runtime de CPU e o
SmolLM2, verifica SHA-256 e publica o manifesto somente quando a instalação está
completa. Nenhuma ferramenta precisa ser instalada manualmente. A instalação é
opcional e não aumenta o pacote do aplicativo com os pesos do modelo.

**Remover IA local** cancela a instalação/geração, encerra o subprocesso e remove
modelo, runtime, manifesto e logs. Não apaga a chave da API. **Limpar descrições
geradas** limpa separadamente o cache de descrições das duas opções.

## Organização e pontos de integração

| Parte | Responsabilidade |
| --- | --- |
| `api/internal/infrastructure/localai` | Artefatos, instalação, hardware, processo, cliente de inferência, prompt, validação e fila |
| `api/internal/ports/local_ai.go` | Interfaces de geração e gerenciamento local |
| `api/internal/application/ai_service.go` | Seleção explícita do motor e cache compartilhado |
| `api/internal/infrastructure/huggingface` | Adaptador de API existente, independente do runtime local |
| `api/internal/transport/http/handler/local_ai_handler.go` | Instalação, status, configurações e remoção |
| `src/features/ai` | Preferências, controles Local/API, traduções, status e hook das descrições |
| `src/api/ai.ts`, `src/api/localAI.ts` | Fronteira HTTP do frontend |

O composition root `api/cmd/server/main.go` registra o gerador, as rotas, o
encerramento e o callback de liberação de recursos antes de abrir um jogo.
O módulo de emulação recebe apenas um callback genérico `WithBeforeLaunch`, sem
importar IA. As páginas de catálogo e biblioteca usam o mesmo `useDescriptionAI`.

Para retirar o adaptador local do código, os pontos de registro ficam no composition
root e no grupo opcional `RouterDeps.LocalAI`; o gerador por API continua em sua
interface atual. No frontend, os controles estão concentrados em `src/features/ai`
e `aiPreferencesShape` é o único ponto de integração com as preferências.

## Dados e cache

```text
<RETRORB_DATA_DIR>/
  ai/
    runtime/b13077/...
    models/smollm2-360m-q4_k_m.gguf
    manifests/model.json
    manifests/*-*.txt              # licenças
    logs/inference.log             # rotação de 4 MiB
  cache/cache.db                   # SQLite já existente
```

O projeto já tem `ports.LocalCache`, SQLite em WAL e limpeza de cache pela UI.
Por isso, as descrições reutilizam `kv_cache`, namespace `ai_desc`, em vez de criar
outro banco ou uma tabela paralela. O SHA-256 da chave inclui identificador do
jogo, título, plataforma, descrição original, metadados, motor, modelo, versão do
runtime/prompt e idioma. Alterar dados, modelo ou prompt invalida a reutilização;
**Regenerar** ignora o cache. As credenciais nunca entram na chave nem no conteúdo
do cache. O prazo de expiração é de um ano; uma remoção explícita pode limpá-lo antes.

O índice legado por título/plataforma é mantido apenas para sincronizar descrições
com `retrorb.json` de jogos instalados. A geração não consulta esse índice. Um
texto previamente salvo só é mostrado para o modelo atualmente selecionado, sem
ser inserido artificialmente no cache dos novos hashes.

## Recursos e ciclo de vida

- CPU apenas; 2 threads por padrão, configuráveis entre 1 e 8, limitadas à CPU real.
- Contexto de 1.024 tokens, saída de até 256 tokens, uma inferência simultânea.
- Fila limitada a 32 pendências, prioridade para a visualização mais recente e
  coalescência de solicitações idênticas. Cancelar um consumidor não cancela outro
  que ainda aguarda o mesmo resultado.
- Encerramento após 15 segundos de inatividade por padrão; intervalo configurável.
- Tempo limite de 60 segundos, incluindo inicialização e as duas tentativas.
- Porta dinâmica em `127.0.0.1`, chave aleatória por execução e UI do llama desativada.
- Prioridade baixa; memória disponível mínima de 750 MiB. Computadores com menos de
  2.500 MiB de RAM total não são elegíveis para instalação local nesta versão.
- O callback de lançamento cancela gerações e descarrega o motor antes de iniciar
  o emulador. O estado real da emulação bloqueia novas inferências até o fim do jogo,
  quando **Pausar durante jogos** está ligado.
- O fechamento da API encerra o processo. No Linux, `Pdeathsig` também protege
  contra morte abrupta do processo pai; no Windows, um Job Object usa kill-on-close.

Os runtimes fixados atendem Linux e Windows, amd64 e arm64. Os arquivos CPU oficiais
usam variantes de instruções, incluindo alternativas a AVX2; AVX2 não é uma
exigência imposta pelo aplicativo. A compatibilidade real de CPUs antigas e dos
sistemas operacionais ainda exige validação nessas máquinas. Plataformas sem
artefato compatível continuam com a opção por API disponível.

## Qualidade e apresentação

A descrição original aparece imediatamente. O aprimoramento pode substituí-la
quando uma geração válida termina; o usuário pode voltar à origem pelo seletor.
Datas, desenvolvedor, publicadora e outros dados objetivos continuam vindo dos
metadados do catálogo. Somente o jogo aberto é solicitado.

O prompt curto usa apenas os campos fornecidos, omite dados ausentes e prioriza
inglês. Uma gramática mínima fixa o cabeçalho `## Overview`; o restante é gerado
pelo modelo. A primeira tentativa solicita visão geral, gameplay e características;
se a validação falhar, a segunda pede uma visão geral mais simples.

Os metadados são apresentados como fatos legíveis. Campos booleanos negativos
continuam no validador, mas não viram palavras-chave de características no prompt:
nos testes, `cooperative: false` em JSON induzia o modelo pequeno a descrever modo
cooperativo afirmativamente. A versão do prompt muda quando esse formato muda.

A validação rejeita respostas vazias, truncadas, longas, repetitivas, HTML, links
perigosos, tokens de controle, anos não fornecidos, contagens de jogadores
inconsistentes, contradições com o modo cooperativo e exclusividade sem suporte na
descrição. O limite de 150 palavras é verificado, assim como anos de lançamento que
contradigam a data da plataforma nos metadados. Isso reduz erros detectáveis, mas **não comprova a veracidade de toda a
prosa**. Se ambas as tentativas falharem, o original permanece visível.

O renderer reutiliza `MarkdownContent` e o parser seguro já existentes no projeto,
em vez de adicionar uma dependência de Markdown. HTML não é executado e links
passam pela validação HTTPS de `safeUrl`.

## Versões e fontes

O manifesto embarcado `artifacts.json` fixa URLs e SHA-256. Atualizações exigem
editar esse manifesto e repetir os testes; não há descoberta de “latest” no app.

- [llama.cpp b13077](https://github.com/ggml-org/llama.cpp/releases/tag/b13077),
  com os hashes publicados nos assets oficiais.
- [GGUF SmolLM2 360M Q4_K_M](https://huggingface.co/bartowski/SmolLM2-360M-Instruct-GGUF),
  revisão `7be6f65f1db715fe5dc5a4634c0d459b4eed42ec`, 270.590.880 bytes (~271 MB).
- [Modelo original SmolLM2](https://huggingface.co/HuggingFaceTB/SmolLM2-360M-Instruct).

As licenças MIT do runtime e Apache 2.0 do modelo acompanham a instalação.

## Avaliação realizada

O resumo está em [`evaluation.json`](./evaluation.json). A avaliação inicial usou
100 jogos reais de 11 plataformas, 2 threads e o prompt v2. Foram registradas 99
respostas, mas apenas **53/100** passaram quando os critérios finais, mais rigorosos,
foram reaplicados sem gerar novos textos. Isso motivou o ajuste do prompt e não é
uma taxa de aprovação do fluxo final.

O prompt v3 foi então executado em cinco casos que antes contrariavam o modo
cooperativo: quatro foram aceitos; um manteve o original porque confundiu o ano da
versão original com o lançamento da plataforma selecionada. A amostra final é
pequena e não substitui uma avaliação de 100 jogos com essa versão do prompt.

A mediana da avaliação inicial foi de 7,43 segundos e o p95 de 11,04 segundos.
No pré-teste, o pico de RSS observado do processo foi de cerca de 373 MiB, incluindo
as páginas do modelo. O teste real de ciclo de vida confirmou descarga por
inatividade, reinicialização, parada ao jogar e encerramento. São medições do host
de desenvolvimento Linux amd64, sem garantia de desempenho em computadores modestos.
Windows foi verificado por compilação cruzada; execução no Windows, ARM64 e CPUs
sem AVX2 ainda precisa ser testada nesses equipamentos.

## Verificação reproduzível

Os testes comuns são offline e não baixam pesos. Use `go test -race` nos módulos
alterados, `npm test`, `npx tsc -b` e o spec `tests/e2e/ai-descriptions.spec.ts`.

Para uma avaliação real, forneça um JSON com uma lista de `DescriptionInput`
contendo `game_id`, `name`, `platform`, `description` e `metadata`:

```bash
cd api
go run ./cmd/aibench -dir /tmp/retrorb-ai-eval -inputs /caminho/inputs.json \
  -out /tmp/ai-results.json -limit 100 -install
RETRORB_TEST_LOCAL_AI_DIR=/tmp/retrorb-ai-eval \
  go test ./internal/infrastructure/localai -run TestRealRuntimeLifecycle -v
RETRORB_TEST_AI_BENCHMARK=/tmp/ai-results.json \
  go test ./internal/infrastructure/localai -run TestReviewRecordedBenchmark -v
```

`-install` autoriza explicitamente o download da avaliação. O comando registra a
latência e o resultado da validação por jogo; aprovação estrutural não é uma nota
de precisão factual. O teste opcional de ciclo de vida verifica descarga por
inatividade, reinicialização, suspensão ao jogar e encerramento.
