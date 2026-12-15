# Instalar o OTZ

[English](../en/INSTALL.md) · [Español](../es/INSTALL.md) · **Português**

Use seu próprio cliente 8.60 para testar o primeiro login.

## Obter o servidor

Baixe o pacote para o seu sistema no [GitHub Releases](https://github.com/bitebait/otz/releases/latest) e extraia numa pasta em que você possa gravar. O pacote traz o executável, o `config.lua.dist`, o datapack inicial, a pasta de mods e os schemas do banco.

| Sistema | Sufixo do arquivo |
|---|---|
| Windows x86-64 | `windows-amd64.zip` |
| Linux x86-64 ou ARM64 | `linux-amd64.tar.gz` ou `linux-arm64.tar.gz` |
| macOS Intel ou Apple silicon | `macos-amd64.tar.gz` ou `macos-arm64.tar.gz` |

### Verificar o download

Compare o hash SHA-256 do pacote com o que consta em `SHA256SUMS.txt`. Use `sha256sum -c SHA256SUMS.txt --ignore-missing` no Linux, `shasum -a 256 <arquivo>` no macOS ou `Get-FileHash -LiteralPath '<arquivo>' -Algorithm SHA256` no PowerShell. Se o hash não bater, baixe o pacote de novo.

No Windows, o SmartScreen pode mostrar um aviso porque o executável ainda não tem assinatura comercial. Mantenha o SmartScreen ligado. Se a versão trouxer atestado de build do GitHub, confira com o [GitHub CLI](https://cli.github.com/): `gh attestation verify '<arquivo>' --repo bitebait/otz`.

Para verificar a imagem de contêiner, use o digest em vez de uma tag: `gh attestation verify 'oci://ghcr.io/bitebait/otz@sha256:<digest>' --repo bitebait/otz`.

### Compilar a partir do código-fonte

Instale o Git e a versão do Go indicada em [go.mod](../../go.mod) e clone o repositório. Em uma instalação mínima do Linux, instale o Bash para rodar `./build.sh`.

```sh
git clone https://github.com/bitebait/otz.git
cd otz
```

| Sistema | Na raiz do repositório | Resultado |
|---|---|---|
| Linux ou macOS | `./build.sh` ou `make build` com o Make instalado | `./otz` |
| Windows | `.\build.bat` | `.\otz.exe` |

Os dois scripts mostram o progresso da compilação e usam o Go com CGO desativado. Se você abrir `build.bat` com duplo clique, a janela fica aberta até você pressionar uma tecla. Se o Windows bloquear a verificação de PowerShell/CIM que mantém a janela aberta, rode `.\build.bat` em um terminal para ver o resultado. Defina `VERSION` (por exemplo `VERSION=0.2.0 ./build.sh`, ou `set VERSION=0.2.0` antes de `.\build.bat`) para incluir uma versão de lançamento em `--version`. Por padrão as compilações usam `dev`.

Os executáveis para Windows incluem o ícone do OTZ, mesmo com `go build ./cmd/otz` direto na raiz do repositório. Os pacotes para Linux e macOS incluem o logo em `docs/assets/otz-mark.svg`.

Para compilar e rodar a pilha local com Docker Compose (`bash deploy/docker-local.sh`), instale Bash, OpenSSL, Docker Compose 2.24.1 ou mais recente e Docker Buildx (`docker-buildx-plugin` no Linux, ou Docker Desktop). Veja [Teste local com Docker Compose](OPERATIONS.md#teste-local-com-docker-compose).

## Iniciar com SQLite

Antes de iniciar, bloqueie o acesso às portas TCP `7171` e `7172` no firewall ou use os comandos abaixo para testar só na sua máquina. A configuração anuncia `127.0.0.1`, escuta em `0.0.0.0` (todas as interfaces IPv4) e habilita o Account Manager com conta `1` e senha `1`.

Rode estes comandos na pasta do pacote ou na raiz do repositório com um usuário comum.

**Linux ou macOS (Bash)**

```bash
TFS_FORCE_LOOPBACK=1 ./otz
```

**Windows (PowerShell)**

```powershell
$env:TFS_FORCE_LOOPBACK = '1'
.\otz.exe
```

Com as portas bloqueadas no firewall, você também pode rodar `./otz` sem a variável ou abrir `otz.exe` com duplo clique no Windows. Se a inicialização falhar e o OTZ for o único processo conectado ao console, ele espera você apertar Enter para dar tempo de ler o erro.

Sem `--config`, o OTZ copia `config.lua.dist` para `config.lua` se o arquivo estiver ausente e cria `theforgottenserver.s3db` a partir de `schemas/sqlite.sql` se o banco ainda não existir. Siga o [início rápido](../../README.pt-BR.md#início-rápido) para criar sua conta no datapack incluído.

O `--init-sqlite` usa o caminho de `sqlFile` no `config.lua` ou, se ele não estiver definido, `theforgottenserver.s3db`. Para escolher outro arquivo, rode `./otz --init-sqlite local.s3db` e use o mesmo caminho em `sqlFile` antes de subir o servidor. O comando recusa sobrescrever um banco que já existe.

## Usar MySQL ou MariaDB

Se o servidor for novo, importe `schemas/mysql.sql` num banco vazio. Se ainda não tiver um `config.lua`, copie `config.lua.dist` para `config.lua`. Antes de iniciar, defina `sqlType = "mysql"` e preencha `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser` e `sqlPass`. A importação cria triggers SQL. Se o binlog exigir permissões elevadas, peça ao administrador do banco para fazer a importação. Use uma conta de banco só para o OTZ. Se já tiver um banco, siga o [guia de migração](MIGRATION.md).

## Usar com um site de contas externo (AAC)

O OTZ entrega apenas a engine do servidor. Ele funciona com [sites de contas externos já testados](MIGRATION.md#sites-de-contas-aac) que compartilham seu banco MySQL 8 ou MariaDB 11 (`schemas/mysql.sql`).

### Exemplo (OTZ + MyAAC na mesma máquina)

1. Importe `schemas/mysql.sql` num banco vazio e crie um usuário dedicado para o OTZ (e outro para o site, se quiser isolar permissões).
2. No `config.lua` do OTZ, configure o banco, desative o Account Manager do jogo e alinhe o formato de senha e o intervalo de status:

```lua
accountManager = false
sqlType = "mysql"
sqlHost = "127.0.0.1"
sqlPort = 3306
sqlUser = "otz"
sqlPass = "<sua_senha_do_banco>"
sqlDatabase = "forgottenserver"
encryptionType = "bcrypt"       -- use o mesmo hash configurado no seu AAC (ex.: bcrypt ou sha1)
statusTimeout = 5000           -- 5 segundos entre consultas de status do mesmo IP
```

3. No instalador do MyAAC (ou no `config.local.php`), aponte `server_path` para a pasta do OTZ. Por padrão, o MyAAC lê `sql*`, `encryptionType` e `data/` direto do `config.lua`, igual ao TFS 0.4:

```php
<?php
$config['server_path'] = '/srv/otz/';
$config['client'] = '860';
$config['character_towns'] = [1]; // ajuste para os town_id do seu mapa
```

Para usar um **usuário de banco separado** no site (ou outro host/hash), adicione `$config['database_overwrite'] = true;` junto de `database_host`, `database_port`, `database_user`, `database_password`, `database_name` e `database_encryption` (sem `database_overwrite`, o MyAAC ignora esses campos e usa o `config.lua`).

No MyAAC, **Create Character** copia da tabela `players` o modelo da vocação escolhida (`Sorcerer Sample`, `Druid Sample`, `Paladin Sample` e `Knight Sample` por padrão, com `Rook Sample` opcional para a vocação 0). Crie os modelos pelo instalador do MyAAC ou manualmente se você importou o schema por conta própria, e configure os nomes em **Admin Panel → Settings → Create Character** (essa opção substitui a configuração antiga `$config['character_samples']`).

4. Antes de abrir ao público: troque a senha ou remova a conta inicial `1`/`1` no banco, rode `./otz --check`, alinhe o intervalo de status do site ao `statusTimeout` (para evitar falso aviso de servidor offline), publique o site em HTTPS e mantenha a porta `3306` fechada ao público.

Para conectar o site ao Docker Compose, veja o [guia de operação](OPERATIONS.md#usar-um-site-de-contas-externo-aac). A imagem do Docker é publicada para `linux/amd64` e `linux/arm64`; para fixar uma versão ou um digest publicado, veja [Escolher a imagem do OTZ](OPERATIONS.md#escolher-a-imagem-do-otz).

## Conferir a configuração

Ao iniciar, o OTZ confere as chaves do `config.lua`, as pastas do datapack e dos mods, os arquivos de itens, o mapa e o arquivo SQLite. No MySQL ou MariaDB, também avisa se o `max_allowed_packet` estiver baixo com o armazenamento de casas ligado. As mensagens da inicialização mostram o que ajustar.

Para conferir uma migração ou automatizar a checagem no CI, use o comando opcional `./otz --check` (`.\otz.exe --check`). Ele confere a sintaxe das bibliotecas Lua em `data/lib/` e dos scripts registrados nos XMLs sem executá-los. Também aponta tabelas SQL ausentes e problemas de codificação de texto. A checagem é somente de leitura: não abre portas, não cria a configuração nem o banco e não altera o banco existente. Rode `./otz --help` para ver todas as opções.

Se o login local falhar, confira se o servidor está online e se o cliente aponta para a porta `7171`. Se testar de outra máquina, confira o endereço anunciado em `ip` e libere no firewall só os clientes do teste para as portas de login e jogo (`7171` e `7172` por padrão).

Veja como abrir o servidor para jogadores e cuidar da conta inicial (conta `1`, senha `1`) no [guia de operação](OPERATIONS.md).
