# Compatibilidade

[English](../en/COMPATIBILITY.md) · [Español](../es/COMPATIBILITY.md) · **Português**

O OTZ implementa o protocolo 8.60 e o modelo de servidor do TFS 0.4, usando `r3777` como código de referência para datapacks, `config.lua`, schemas SQL e API Lua. Para a cobertura linha a linha, veja a [matriz técnica de compatibilidade](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

O OTZ implementa `1.499` dos `1.500` itens mapeados do `r3777`. A lista inclui `77` opcodes 8.60 de entrada e `139` de saída, `54` mensagens e comandos de Admin e Manager, `399` funções da API Lua da engine, `130` funções de `data/lib`, `93` prefixos de constantes, `234` chaves do `config.lua`, `234` registros XML e `31` tabelas SQL. Só falta o antigo `ProtocolHTTP`, que já vinha desativado na compilação padrão do `r3777`. Não há itens pendentes nem parciais.

## Datapacks do TFS 0.4

O OTZ foi testado de ponta a ponta em 8.60 com datapacks e mods originais de quatro revisões. A validação incluiu checagem de configuração, inicialização, login, movimentação, chat, combate, magias, diálogos com NPCs, comandos, registro de mortes e persistência após reinício limpo. Os arquivos do datapack foram usados sem alterações, com exceção do ajuste do `r3749` descrito abaixo.

| Revisão | SQLite | MySQL (estrito) / MariaDB | Notas |
|---|---|---|---|
| `r3777` | Aprovado | MariaDB aprovado | Revisão de referência para API e comportamento. |
| `r3884` | Aprovado | Ambos aprovados | O OTZ lê `pickupable`, `text` e `date` de `items.xml` e usa o texto e a data do tipo quando o item não tem valores próprios. Apagar o texto de um item editável mantém o texto vazio depois de salvar e recarregar. No XML, a data usa segundos desde a época Unix, num inteiro de 32 bits sem sinal. Veja as notas sobre Lua abaixo. |
| `r3973` | Aprovado | — | Datapack original validado em 8.60. |
| `r3749` | Aprovado, com observação do projeto original | — | O `data/lib/000-constant.lua` original tem uma vírgula sobrando que impede carregar a biblioteca Lua até ser removida numa cópia; login, combate, registro de mortes e salvamento funcionam direto. |

Rode `./otz --check` para apontar erros de sintaxe Lua por arquivo e linha antes de subir o servidor.

No macOS, a CI roda os testes de pacote e o `build.sh`, com um job separado para `internal/boot`. Os binários distribuídos ainda precisam de teste ponta a ponta no macOS.

### Lua em scripts customizados do r3884

- `getPlayerSkillLevel(cid, skill)` retorna por padrão o nível base, como no `r3777`. Passe `false` como terceiro argumento para obter o nível efetivo. Em `getCreatureMaxHealth`, `getCreatureMaxMana` e `getPlayerSoul`, passe `true` como segundo argumento para obter o valor base. Use booleanos do Lua nessas opções. Tanto `0` quanto `"0"` valem como verdadeiro no Lua.
- `getTownTemplePosition` sempre lê o ID da cidade no primeiro argumento. O storage de criaturas e o global do Lua aceitam chaves numéricas e de texto; veja [Migração](MIGRATION.md#ajustes-do-banco).
- `dodirectory` carrega arquivos Lua a partir do diretório de dados configurado. Passe `true` como segundo argumento para incluir subdiretórios. O diretório de dados pode ser um link simbólico, mas links e junções do Windows dentro dele são recusados.
- `--check` valida os scripts Lua referenciados em arquivos XML de `data/npc` com raiz `<npc>`. Durante o logout, o NPC mantém o foco no jogador até o evento de desaparecimento liberar o foco. Em vendas para NPC, `doPlayerRemoveItem` respeita a opção do cliente de ignorar itens equipados quando `ignoreEquipped` é omitido.

## Estabilidade e proteções integradas

O OTZ preserva a jogabilidade 8.60 com foco em segurança, persistência atômica e estabilidade em execução.

| Área | Como o OTZ opera |
|---|---|
| Isolamento de entrada Lua | Trata entradas de jogadores em livros, reportes, opcodes, talkactions e NPCs só como texto, nunca como código. |
| Consultas SQL e escape | Usa gravações parametrizadas e escape seguro, inclusive no SQLite e em curingas LIKE. |
| Validação de pacotes e mapas | Aplica checagens estritas de tamanho, cálculos e profundidade de containers, encerrando sessões malformadas. |
| Saves atômicos de economia | Grava trades, vendas de casas, banco, correio e guerras de guilda em transação SQL única com reversão em erro, sem duplicar item nem gold. |
| Integridade do banco | Grava lotes completos no MySQL, converte o `encryptionType` de todas as contas numa única transação e para com segurança em erros SQL. |
| Lojas e pagamentos a NPC | Valida as moedas e cobra o pagamento do NPC antes da entrega, com reembolso seguro. |
| Proteção de itens em casas | Resgata itens móveis de containers fixos removidos para o piso da casa ou Depot, ou isola a casa com segurança. |
| Reloads e loops seguros | Mantém a configuração anterior se o reload falhar e corta loops de teleporte ou NPC com segurança. |
| Bans e visibilidade | Revalida bans persistidos no banco de dados e aplica checagens de visibilidade para criaturas invisíveis e Ghost Mode. |
| Admin e limites por IP | Restringe Admin e Manager a `127.0.0.1` por padrão e limita tabelas de rastreamento por IP. |
| Combate, frags e visão | Aplica dia de frag de 86400 s, regras consistentes de skull e checagem de visão entre andares. |
| Comandos, logs e codificação | Valida `/attr` e `/reload mods`, cria `logs/talkactions/` automaticamente e converte acentos Latin-1 com segurança. |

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
