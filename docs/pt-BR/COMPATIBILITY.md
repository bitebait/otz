# Compatibilidade

[English](../en/COMPATIBILITY.md) · [Español](../es/COMPATIBILITY.md) · **Português**

O OTZ implementa o protocolo 8.60 e o modelo de servidor do TFS 0.4, usando `r3777` como código de referência para datapacks, `config.lua`, schemas SQL e API Lua. Para cobertura linha por linha e referências ao código original, consulte a [matriz técnica de compatibilidade](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

O OTZ implementa `1.499` dos `1.500` itens mapeados do `r3777`. A lista inclui `77` opcodes 8.60 de entrada e `139` de saída, `54` mensagens e comandos de Admin e Manager, `399` funções da API Lua da engine, `130` funções de `data/lib`, `93` prefixos de constantes, `234` chaves do `config.lua`, `234` registros XML e `31` tabelas SQL. Só falta o antigo `ProtocolHTTP`, que já vinha desativado na compilação padrão do `r3777`. Não há itens pendentes nem parciais.

## Datapacks do TFS 0.4

O OTZ foi testado de ponta a ponta em 8.60 com datapacks e mods originais de quatro revisões. A validação incluiu checagem de configuração, inicialização, login, movimentação, chat, combate, magias, diálogos com NPCs, comandos, registro de mortes e persistência após reinício limpo. Os arquivos do datapack foram usados sem alterações, com exceção do ajuste do `r3749` descrito abaixo.

| Revisão | SQLite | MySQL 8 Strict / MariaDB 11 | Notas |
|---|---|---|---|
| `r3777` | Aprovado | MariaDB 11 aprovado | Revisão de referência para API e comportamento. |
| `r3884` | Aprovado | Ambos aprovados | O OTZ lê `pickupable`, `text` e `date` de `items.xml` e usa o texto e a data do tipo quando o item não tem valores próprios. Apagar o texto de um item editável mantém o texto vazio depois de salvar e recarregar. No XML, a data usa segundos desde a época Unix, num inteiro de 32 bits sem sinal. Veja as notas sobre Lua abaixo. |
| `r3973` | Aprovado | — | Datapack original validado em 8.60. |
| `r3749` | Aprovado, com observação do projeto original | — | O `data/lib/000-constant.lua` original tem uma vírgula sobrando que impede carregar a biblioteca Lua até ser removida numa cópia; login, combate, registro de mortes e salvamento funcionam direto. |

Rode `./otz --check` para apontar erros de sintaxe Lua por arquivo e linha antes de subir o servidor.

No `macos-latest`, a CI roda os testes de pacote e o `build.sh`, com um job separado para `internal/boot`. Os binários distribuídos ainda precisam de teste ponta a ponta no macOS.

### Lua em scripts customizados do r3884

- `getPlayerSkillLevel(cid, skill)` retorna por padrão o nível base, como no `r3777`. Passe `false` como terceiro argumento para obter o nível efetivo. Em `getCreatureMaxHealth`, `getCreatureMaxMana` e `getPlayerSoul`, passe `true` como segundo argumento para obter o valor base. Use booleanos do Lua nessas opções. Tanto `0` quanto `"0"` valem como verdadeiro no Lua.
- `getTownTemplePosition` sempre lê o ID da cidade no primeiro argumento. O storage de criaturas e o global do Lua aceitam chaves numéricas e de texto; veja [Migração](MIGRATION.md#ajustes-do-banco).
- `dodirectory` carrega arquivos Lua a partir do diretório de dados configurado. Passe `true` como segundo argumento para incluir subdiretórios. O diretório de dados pode ser um link simbólico, mas links e junções do Windows dentro dele são recusados.
- `--check` valida os scripts Lua referenciados em arquivos XML de `data/npc` com raiz `<npc>`. Durante o logout, o NPC mantém o foco no jogador até o evento de desaparecimento liberar o foco. Em vendas para NPC, `doPlayerRemoveItem` respeita a opção do cliente de ignorar itens equipados quando `ignoreEquipped` é omitido.

## Correções herdadas do TFS 0.4

Mantendo as regras esperadas de jogo do TFS 0.4, o OTZ corrige defeitos herdados do código de referência em segurança, persistência, estabilidade e mecânicas. A tabela abaixo resume cada grupo pelo efeito visível; a lista item por item com arquivo e linha está na [matriz técnica de compatibilidade](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

| Área | O que falhava no TFS 0.4 | Como o OTZ resolve |
|---|---|---|
| **Injeção de código Lua** | Texto digitado pelo jogador em livros, relatórios de bug, opcodes estendidos, talkactions e scripts de NPC entrava direto como código Lua. | Trata a entrada do jogador como dado (texto), nunca como código executável. |
| **SQL injection e escape** | Consultas montadas por concatenação, escape truncado no SQLite e curingas `LIKE` (`%`/`_`) sem escape em buscas de contas, personagens e guildas. | Usa gravações parametrizadas, escape seguro, rejeição de bytes inválidos e comparação literal de curingas no SQLite. |
| **Estouros de buffer e pacotes malformados** | Buffers fixos em MOTD e salvamento, leitura além do fim do pacote (como no autowalk) e recursão sem limite em mapas OTBM e mochilas. | Valida tamanho de cada pacote e limite de leitura em mapas e contêineres, encerrando sessões com pacotes truncados. |
| **Dupes em trocas, casas, banco e correio** | Salvamentos separados permitiam duplicar itens ou ouro em trocas, vendas de casa, transferências bancárias, correio offline e guerras; personagens com `save = 0` ainda moviam itens. | Grava todas as partes numa transação atômica, checa estouro de saldo, desfaz em caso de erro e bloqueia transferências de personagens congelados (`save = 0`). |
| **Resgate de itens em casas no boot** | Itens móveis guardados dentro de contêineres fixos removidos do mapa sumiam silenciosamente ao iniciar. | Move esses itens para o piso da casa ou para o depot do dono; se não houver destino válido ou houver dado corrompido, coloca a casa em quarentena sem apagar nada do banco. |
| **Crashes em reloads** | Recarregar vocações, `config.lua` com erro, mods ou eventos podia derrubar o servidor ou deixar referências inválidas em scripts. | Aplica reloads com segurança e mantém a configuração anterior intacta se o novo arquivo tiver erro. |
| **Divisão por zero e loops infinitos** | Itens com `worth <= 0`, intervalos zerados de NPC ou summon, `include` cíclico em NPC, loops de teleporte e valores `NULL` no SQLite derrubavam o servidor. | Valida limites antes de dividir, interrompe ciclos de `include` e teleporte, registra um loop de teleporte no máximo uma vez por minuto, interrompe a mesma criatura ou o mesmo item após 64 teleportes aninhados e trata colunas `NULL` do SQLite com segurança. |
| **Banimentos, listas de casa e camas** | Banimentos de personagem consultavam ID temporário em vez do registro no banco; listas de casa e camas não revalidavam permissão ao confirmar. | Revalida bans de IP, conta, personagem (pelo registro fixo) e namelock antes de entrar no mundo, e confere propriedade/permissão ao editar listas ou deitar na cama. |
| **Privacidade de GM e monstros invisíveis** | Era possível atacar, seguir ou mirar monstros invisíveis pela battle list; convites de party, trade e canal privado denunciavam GMs em *ghost mode*. | Confere visibilidade real em combate, trocas, party e canais, mantendo criaturas invisíveis e GMs ocultos fora de alcance. |
| **Admin, Manager e limites por IP** | Sem chave RSA, o protocolo Admin caía silenciosamente para texto puro; Admin/Manager aceitavam conexões externas; registros antigos de IP nunca expiravam. | Recusa sessões Admin sem chave válida, restringe Admin e Manager ao acesso local (`127.0.0.1`) e limpa registros ociosos de IP após uma hora. |
| **Integridade do banco de dados** | Lotes de gravação no MySQL perdiam a última linha; trocar `encryptionType` convertia só 1 conta; erros ao salvar casas eram ignorados; SQLite não tinha `guilds.balance` e tinha triggers quebrados. | Grava lotes completos, migra todas as contas numa transação, falha de forma segura em erros SQL, inclui `guilds.balance` e corrige os triggers do SQLite. |
| **Combate, frags, skulls e loot** | Janela diária de frags usava `84600 s` em vez de `86400 s`; com `useBlackSkull = false`, jogadores limpos podiam receber red skull; chance de loot perdia precisão; checagem de visão ignorava diferença de andar. | Conta dias de `86400 s`, mantém jogadores limpos sem red skull, preserva a precisão do loot e valida visão entre andares e mana em PvP. |
| **Inventário, lojas, NPCs e raids** | Remover itens quebrava em mochilas aninhadas de mesmo ID; fluidos, pilhas pequenas e cobranças de NPC podiam falhar; `refreshMap` pulava o primeiro item do piso; raids deixavam referências soltas. | Soma estoque de dentro para fora, valida moedas e cobra pagamentos de NPC antes da entrega (com estorno seguro), valida fluidos e pilhas, atualiza todos os itens do piso e limpa referências de raid. |
| **Comandos `/attr` e `/reload`** | No GCC, `/attr destination x y z` gravava `z, y, x`, `rates` e `execute` saíam trocados, `uid` aceitava faixa errada e `balance` negativo estourava; `/reload mods` e `/reload all` falhavam. | Usa a ordem natural em `/attr`, valida `uid` entre `1000` e `65535`, trava `balance` negativo em `0` e suporta `/reload mods` e `/reload all`. |
| **Logs e acentos no cliente 8.60** | Logs de talkactions falhavam silenciosamente se a pasta `logs/talkactions/` não existisse; textos em UTF-8 quebravam acentos nos clientes oficiais 8.60. | Cria `logs/talkactions/` automaticamente e converte textos e nomes para Latin-1 com `clientEncoding = "latin1"` sem corromper bytes legados. |

Por padrão, o movimento de itens segue as regras originais. O [intervalo opcional entre movimentos](OPERATIONS.md) só vale para itens que o jogador move no chão ou entre um slot e o tile em que está. Colocar itens dentro de um contêiner ou tirá-los dele fica fora do limite. Mover o próprio contêiner entre tiles do chão inicia o intervalo. O limite também deixa de fora os movimentos em casas, durante trocas ativas e os feitos pela equipe com privilégios de movimentação, por NPCs ou por scripts.

## OTX2 e TFS 0.3.7

- **TFS 0.3.7:** os testes automatizados cobrem os [recursos opcionais](MIGRATION.md#recursos-nativos-e-opcionais) (como Cast e opções de fields para monstros); ainda falta testar um datapack completo de 0.3.7.
- **OTX2 2.16:** chaves opcionais estão disponíveis, mas a compatibilidade completa com datapacks OTX2 ainda não entra nos alvos validados.

Os avisos de entrada, saída e mudança de nome dos espectadores no canal do Cast usam o modo vermelho (`0x0D`), compatível com clientes 8.60 como o OTClientv8. Os avisos de placar de guerra de guildas usam o mesmo modo.

## Sites de contas

Veja [Sites de contas (AAC)](MIGRATION.md#sites-de-contas-aac) no guia de migração para fluxos validados e observações práticas com MyAAC + Gesior Shop System, Gesior2012 e Znote AAC (`TFS_03`).

## Codificação de texto

Clientes oficiais 8.60 exibem ISO-8859-1 (Latin-1), que cobre acentos do português, espanhol, francês e alemão. Compilações do OTClient configuradas em UTF-8 exibem polonês, russo, chinês, japonês e coreano.

- Use `clientEncoding = "latin1"` (padrão no `config.lua.dist` para instalações novas) quando atender clientes oficiais 8.60 com configuração, scripts ou nomes acentuados em UTF-8. O UTF-8 válido é convertido para Latin-1, bytes Latin-1 legados são preservados e pontuação tipográfica comum (`—`, aspas curvas, reticências) converte para ASCII.
- Use `clientEncoding = "raw"` (padrão da engine quando a chave não existe num `config.lua` antigo) para manter bytes intactos em datapacks Latin-1 legados ou servidores com OTClient em UTF-8. Opcodes estendidos binários, senhas, XML de status e protocolos administrativos preservam sempre os bytes originais.

Siga [Preparar e validar uma cópia](MIGRATION.md#preparar-e-validar-uma-cópia) antes de alterar a codificação num servidor em produção.
