# Instalar OTZ

[English](../en/INSTALL.md) · **Español** · [Português](../pt-BR/INSTALL.md)

Usa tu propio cliente 8.60 para entrar por primera vez.

## Obtener el servidor

Descarga el paquete para tu sistema en [GitHub Releases](https://github.com/bitebait/otz/releases/latest) y extráelo en una carpeta donde puedas escribir. Incluye el ejecutable, `config.lua.dist`, el datapack inicial, la carpeta de mods y los schemas de la base de datos.

| Sistema | Sufijo del archivo |
|---|---|
| Windows x86-64 | `windows-amd64.zip` |
| Linux x86-64 o ARM64 | `linux-amd64.tar.gz` o `linux-arm64.tar.gz` |
| macOS Intel o Apple silicon | `macos-amd64.tar.gz` o `macos-arm64.tar.gz` |

### Verificar una descarga

Compara el hash SHA-256 del paquete con el que figura en `SHA256SUMS.txt`. Usa `sha256sum -c SHA256SUMS.txt --ignore-missing` en Linux, `shasum -a 256 <archivo>` en macOS o `Get-FileHash -LiteralPath '<archivo>' -Algorithm SHA256` en PowerShell. Si el hash no coincide, vuelve a descargar el paquete.

SmartScreen puede mostrar un aviso porque el ejecutable aún no lleva firma. Mantén SmartScreen activado. Si la versión trae un certificado de compilación (attestation) de GitHub, compruébalo con [GitHub CLI](https://cli.github.com/): `gh attestation verify '<archivo>' --repo bitebait/otz`.

Para verificar la imagen de contenedor, usa su digest en lugar de una etiqueta: `gh attestation verify 'oci://ghcr.io/bitebait/otz@sha256:<digest>' --repo bitebait/otz`.

### Compilar desde el código fuente

Instala Git y la versión de Go indicada en [go.mod](../../go.mod), y clona el repositorio. Si tienes una instalación mínima de Linux, instala Bash para ejecutar `./build.sh`.

```sh
git clone https://github.com/bitebait/otz.git
cd otz
```

| Sistema | Desde la raíz del código fuente | Resultado |
|---|---|---|
| Linux o macOS | `go build ./cmd/otz`, `./build.sh` o `make build` | `./otz` |
| Windows | `go build ./cmd/otz` o `.\build.bat` | `.\otz.exe` |

`go build ./cmd/otz` genera directamente un ejecutable independiente (con el icono de OTZ incrustado automáticamente en Windows). `./build.sh` y `.\build.bat` compilan con CGO desactivado, muestran el avance y aceptan `VERSION` (por ejemplo `VERSION=X.Y.Z ./build.sh`; por defecto `dev`). Al hacer doble clic en `build.bat`, la ventana queda abierta hasta que pulses una tecla; si Windows bloquea esa comprobación, ejecútalo desde una terminal. Los paquetes de Linux y macOS incluyen el logo en `docs/assets/otz-mark.svg`.

Para la pila local de Docker Compose en Linux, macOS o Windows, instala Docker Compose (Docker Engine con los complementos Compose y Buildx en Linux, o Docker Desktop en Windows y macOS), copia `.env.example` a `.env` (`chmod 600 .env` en Linux/macOS), define `OTZ_DB_PASSWORD` y ejecuta `docker compose -f docker-compose.local.yml up -d --build`. Consulta [Probar Docker Compose en local](OPERATIONS.md#probar-docker-compose-en-local).

## Iniciar con SQLite

Antes de arrancar, bloquea el acceso a los puertos TCP `7171` y `7172` en el cortafuegos o usa los comandos de abajo para una prueba local. La plantilla anuncia `127.0.0.1`, escucha en `0.0.0.0` (todas las interfaces IPv4) y activa Account Manager con la cuenta `1` y la contraseña `1`.

Ejecuta estos comandos desde la carpeta del paquete extraído (que incluye `config.lua.dist`, `data/`, `mods/` y `schemas/sqlite.sql`) o la raíz del repositorio con un usuario normal.

**Linux o macOS (Bash)**

```bash
TFS_FORCE_LOOPBACK=1 ./otz
```

**Windows (PowerShell)**

```powershell
$env:TFS_FORCE_LOOPBACK = '1'
.\otz.exe
```

Con los puertos protegidos por el cortafuegos, también puedes ejecutar `./otz` sin la variable o hacer doble clic en `otz.exe` en Windows. Si el arranque falla y OTZ es el único proceso conectado a la consola, espera a que pulses Enter para que puedas leer el error.

Al arrancar sin `--config`, OTZ copia `config.lua.dist` a `config.lua` si falta y crea `theforgottenserver.s3db` a partir de `schemas/sqlite.sql` si la base aún no existe. Sigue el [inicio rápido](../../README.es.md#inicio-rápido) para crear tu cuenta en el datapack incluido.

`--init-sqlite` usa la ruta de `sqlFile` en `config.lua` o, si falta, `theforgottenserver.s3db`. Para elegir otro archivo, ejecuta `./otz --init-sqlite local.s3db` y pon esa misma ruta en `sqlFile` antes de iniciar. El comando no sobrescribe una base que ya existe.

## Usar MySQL o MariaDB

Para instalar un servidor nuevo, importa `schemas/mysql.sql` en una base vacía. Si todavía no tienes un `config.lua`, copia `config.lua.dist` a `config.lua`. Configura `sqlType = "mysql"`, `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser` y `sqlPass` antes de arrancar. La importación crea triggers SQL. Si el binlog exige permisos elevados, pide al administrador de la base que la haga. Usa una cuenta de base de datos exclusiva para OTZ. Si ya tienes una base, sigue la [guía de migración](MIGRATION.md).

## Usar con un sitio web de cuentas externo (AAC)

OTZ incluye solo el motor del servidor. Funciona con [sitios web de cuentas externos probados](MIGRATION.md#sitios-web-aac) que comparten su base de datos MySQL o MariaDB (`schemas/mysql.sql`).

### Ejemplo (OTZ + MyAAC en el mismo equipo)

1. Importa `schemas/mysql.sql` en una base vacía y crea un usuario dedicado para OTZ (y otro para el sitio web si quieres separar permisos).
2. En el `config.lua` de OTZ, configura MySQL/MariaDB, desactiva el Account Manager del juego y alinea el formato de contraseña y el intervalo de estado:

```lua
accountManager = false
sqlType = "mysql"
sqlHost = "127.0.0.1"
sqlPort = 3306
sqlUser = "otz"
sqlPass = "<tu_contrasena_db>"
sqlDatabase = "forgottenserver"
encryptionType = "bcrypt"       -- usa el mismo hash configurado en tu AAC (ej.: bcrypt o sha1)
statusTimeout = 5000           -- 5 segundos entre consultas de estado desde la misma IP
```

3. En el instalador de MyAAC (o en `config.local.php`), apunta `server_path` a la carpeta de OTZ. Por defecto, MyAAC lee `sql*`, `encryptionType` y `data/` directamente de `config.lua`, igual que en TFS 0.4:

```php
<?php
$config['server_path'] = '/srv/otz/';
$config['client'] = '860';
$config['character_towns'] = [1]; // ajusta a los town_id de tu mapa
```

Para usar un **usuario de base de datos separado** en el sitio (u otro host/hash), añade `$config['database_overwrite'] = true;` junto con `database_host`, `database_port`, `database_user`, `database_password`, `database_name` y `database_encryption` (sin `database_overwrite`, MyAAC ignora esos campos y lee `config.lua`).

En MyAAC, **Create Character** copia de la tabla `players` el modelo de la vocación elegida (por defecto, `Sorcerer Sample`, `Druid Sample`, `Paladin Sample` y `Knight Sample`, con `Rook Sample` como opción para la vocación 0). Crea los modelos con el instalador de MyAAC o a mano si importaste el esquema por tu cuenta y configura sus nombres en **Admin Panel → Settings → Create Character** (este ajuste sustituye a la opción anterior `$config['character_samples']`).

4. Antes de abrir al público: cambia la contraseña o elimina la cuenta inicial `1`/`1` en la base, ejecuta `./otz --check`, alinea el intervalo de estado del sitio con `statusTimeout` (para evitar falsos avisos de servidor desconectado), sirve el sitio por HTTPS y mantén el puerto `3306` cerrado al público.

Para conectar el sitio con Docker Compose, consulta la [guía de operación](OPERATIONS.md#usar-un-sitio-web-externo-para-las-cuentas-aac). La imagen de Docker se publica para `linux/amd64` y `linux/arm64`; para fijar una versión o un digest publicado, consulta [Elegir la imagen de OTZ](OPERATIONS.md#elegir-la-imagen-de-otz).

## Comprobar la configuración

Al arrancar, OTZ revisa las claves de `config.lua`, las carpetas del datapack y los mods, los archivos de ítems, el mapa y el archivo SQLite. Si usas MySQL o MariaDB con el guardado de casas activo, también avisa si `max_allowed_packet` es demasiado bajo. Los mensajes de inicio te indican qué corregir.

Sobre una copia de un servidor existente (ya con `config.lua` y base de datos), ejecuta `./otz --check` (`.\otz.exe --check`) en modo de solo lectura para validar sintaxis Lua, tablas SQL ausentes y codificación 8.60 sin abrir puertos ni modificar archivos. Consulta `./otz --help` para todas las opciones, la [referencia de `config.lua` (318 claves)](https://otzengine.dev/es/docs/configuration/) o la [guía de actualización](https://otzengine.dev/es/docs/upgrading/).

Si no puedes entrar desde el mismo equipo, confirma que el servidor esté en línea y que el cliente use el puerto `7171`. Si pruebas desde otro equipo, revisa la dirección que anuncias en `ip` y limita el acceso en el firewall a los clientes que van a probar los puertos de login y juego (`7171` y `7172` por defecto).

Consulta cómo abrir el servidor a jugadores y gestionar la cuenta inicial (cuenta `1`, contraseña `1`) en la [guía de operación](OPERATIONS.md).
