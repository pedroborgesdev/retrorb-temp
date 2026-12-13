Fixtures sanitizadas do EdgeEmu para testar o manifesto em `bkp/edgeemu.yaml`.

- `search.html`: 100 resultados de `search=pokemon&system=all` da captura Burp fornecida.
- `console-search.html`: 12 resultados de `search=zelda&system=nintendo-gameboy-advance` da captura.
- `console-empty.html`: primeiros dois itens da listagem sem texto por Game Boy Advance, confirmada por HTTP POST.
- `empty.html`: resposta sem resultados de uma consulta inexistente, confirmada por HTTP POST.

Foram preservados apenas o título da busca e os blocos de resultados, sem headers, cookies, scripts ou dados de sessão. O HEAD de um link de download retornou HTTP 200, `application/octet-stream`, `Content-Disposition: attachment`, `Accept-Ranges: bytes` e 7.579.411 bytes no próprio `edgeemu.net`, sem redirecionamento. O ZIP completo não foi baixado.

O formulário oferece quatro sistemas sem entrada canônica no catálogo atual (Atari Jaguar CD, Amiga CD, Amiga CD32 e Satellaview); eles continuam acessíveis pela busca global, mas não recebem associação de console inventada. MSX/MSX2 é uma categoria combinada do site, associada à entrada MSX.

Uma busca custa um POST, sem enriquecimento. Os resultados observados não têm paginação e a busca geral/listagem vazia retornam até 100 itens; use termos mais específicos para restringir a lista. Detalhes extraem nome/console/arquivo da URL sem solicitar o ZIP como HTML; a verificação normal de disponibilidade continua ativa.

Validação adicional com os handlers reais da aplicação e o transporte de produção: busca geral com 100 resultados, busca de Zelda por GBA com 12 resultados, listagem de GBA sem texto com 100 resultados e detalhes com um arquivo disponível. Um GET com `Range: bytes=0-0` confirmou HTTP 206 e `Content-Range: bytes 0-0/7579411`, transferindo apenas um byte. A seleção de IPs agora prioriza IPv4 após validar todos os endereços DNS; o IPv6 anunciado pelo site expirava nesta rede, enquanto o IPv4 funcionava.
