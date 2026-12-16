# Operar OTZ

[English](../en/OPERATIONS.md) · **Español** · [Português](../pt-BR/OPERATIONS.md)

Aquí puedes ver cómo montar OTZ en una VPS con Docker Compose o systemd. Los archivos de `deploy/` y los de Compose están en el repositorio. Para probarlo en tu equipo, consulta [Instalación](INSTALL.md).

## Perfil de producción

Los ajustes de `deploy/config.production.lua` no cambian tu mapa, tu base de datos ni la IP anunciada. Docker Compose los carga después de `config.lua`; fuera de Docker, copia al final de `config.lua` lo que necesites. Consulta la [referencia completa de `config.lua` (318 claves)](CONFIG.md) para ver cada opción y su valor por defecto.

| Área | Opciones | Para qué sirve |
|---|---|---|
| Red y login | `maxPacketsPerSecond`, `maxConnectionsPerIP`, `maxConnections`, `firstPacketTimeoutMs`, `readTimeoutMs`, `writeTimeoutMs`, `loginBlockSameProtocol` | Limita paquetes por sesión, conexiones por IP y totales, y define los plazos de conexión. Sube `maxConnectionsPerIP` si los jugadores comparten una IP pública. |
| Account Manager | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds` | El perfil mantiene activo el Account Manager del juego (`accountManager = true`). Por defecto permite crear hasta 5 cuentas por IP cada hora. |
| Nombres y apariencia | `reservedNamePatterns`, `forbiddenNames`, `deletePlayersWithMonsterName`, `enforceOutfitColorMax`, `inviteExhaustMs` | Protege nombres reservados, rechaza nombres de monstruos, rechaza colores de outfit inválidos y limita la frecuencia de invitaciones de party. |
| Ítems por tile | `tileLimit`, `protectionTileLimit`, `houseTileLimit` | Limita los ítems por tile, también en zona de protección y en casas. |
| Movimiento de ítems | `antiPushDelay = 0` | Un entero positivo en milisegundos limita la frecuencia con la que cada jugador puede mover ítems entre casillas distintas o entre una ranura del inventario y la casilla que ocupa. Al recargar `config.lua`, el nuevo intervalo se aplica al siguiente traslado efectivo. Cero desactiva el límite de inmediato. Si lo reactivas, cualquier intervalo aún vigente conserva su plazo original. Salir y volver a entrar borra el intervalo del jugador. |
| Contraseñas | `encryptionType = "bcrypt"`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Guarda las contraseñas nuevas con `bcrypt` y actualiza las antiguas cuando el jugador entra. |
| Observabilidad | `metricsListen`, `enablePprof`, `slowScriptThresholdMs`, `slowTickThresholdMs` | El perfil de producción activa las métricas en loopback por defecto. También puedes registrar las llamadas Lua y los ciclos del juego que tarden demasiado. |
| PROXY protocol | `proxyProtocol`, `proxyTrustedCIDRs` | Bloque comentado: actívalo solo detrás de un proxy de confianza. |

El modo espectador de Cast está activado por defecto. Con `displayPlayersLogging = true`, la consola del servidor escribe las líneas de entrada y salida de los jugadores. Las opciones adicionales de Cast, AutoLoot, el filtro de publicidad y otras opciones de juego están comentadas en `config.lua.dist`.

### Contraseñas

Antes de activar `bcrypt` en una base existente, confirma que tu AAC acepta el formato y que la columna `accounts.password` admite 60 caracteres. Haz una copia de seguridad. Volver a un servidor antiguo después de guardar contraseñas `bcrypt` exige restaurar las contraseñas anteriores o restablecer las convertidas. El servidor lee el modo de hash anterior de `server_config.encryption`. Si falta, indica el modo anterior en `bcryptLegacyType` antes de activar `bcryptUpgradeOnLogin`.

- Al arrancar, OTZ comprueba la configuración, las rutas y la base de datos. Para revisar cambios antes de reiniciar, ejecuta `./otz --check --config config.lua` desde la carpeta del servidor. La revisión completa es opcional y se hace sin abrir puertos ni modificar la base. Muestra los problemas del datapack con el archivo y, cuando se conocen, la línea o la posición en bytes. Si falta el catálogo de objetos, también comprueba la estructura del mapa. Los avisos sobre mayúsculas y minúsculas aparecen en `paths` en Linux y en `datapack` en Windows.
- Los avisos de API Lua no disponible indican la API, la ubicación en el script y el callback cuando se pueden identificar. Cada máquina virtual de Lua resume los avisos repetidos en el siguiente diagnóstico una vez transcurridos los 60 segundos, o al cerrarse.

### Opciones de línea de comandos

- Las opciones con valor admiten `--opción VALOR` y `--opción=VALOR`, y `./otz --help` las agrupa por propósito. Si el valor contiene `=`, usa la forma separada (`--config profiles/a=b.lua`), porque `--config=profiles/a=b.lua` descarta el texto desde el segundo `=`. Los colores solo aparecen en terminales interactivas. `--no-color`, un `NO_COLOR` o `CI` no vacío y `TERM=dumb` los desactivan, y los archivos de registro nunca contienen códigos de color. La primera variable con valor de `LC_ALL`, `LC_MESSAGES`, `LANG` indica el idioma de las sugerencias de `--check` (EN, ES o PT-BR, con inglés por defecto).
- `--runfile ARCHIVO` o `runFile` escribe el ID del proceso en `ARCHIVO` mientras OTZ funciona y deja el archivo vacío en un apagado normal. Los nombres cortos como `r` funcionan. En `runFile`, los valores exactos `""`, `0`, `false` y `no` desactivan el archivo de PID. En la línea de comandos usa `--runfile=0`, porque un `--runfile=` vacío conserva el ajuste `runFile`. Si OTZ no puede escribir el PID, el arranque avisa con la ruta y la causa y continúa.

## Límites de conexión y admisión

Configura estos controles opcionales en `config.lua` o en el perfil de producción. Prueba los cambios en una copia antes de abrir los puertos. Estos límites se aplican cuando el tráfico ya ha llegado al servidor. Si necesitas proteger la red del servidor, usa el filtrado de tu proveedor.

- `maxPacketsPerSecond` limita los paquetes completos del cliente por sesión. El servidor cierra la sesión que supera el límite.
- `maxConnectionsPerIP` y `maxConnections` limitan las conexiones simultáneas de login, juego y estado en todos los puertos. OTZ reserva una plaza antes del handshake, la libera al cerrar la conexión y corta de inmediato las conexiones que exceden el límite. Ten en cuenta las IP públicas compartidas. Como punto de partida, prueba `maxConnections = 640`, `maxConnectionsPerIP = 4` y `maxPacketsPerSecond = 40` y ajusta según la carga medida. El endpoint opcional `/metrics` publica `tfs_admission_refused_total` con los motivos `per_ip` y `max_conns`. Ambas series se ven en cero y excluyen los rechazos durante el apagado.
- Define `managerPort = 0` en `config.lua` para apagar el protocolo Manager. El log de arranque muestra entonces `> Manager protocol disabled (managerPort = 0).` Cualquier otro valor deja el Manager solo en loopback.
- La tabla que controla la frecuencia de conexiones registra hasta 65.536 direcciones IP. Si sigue llena tras la depuración, el servidor rechaza las conexiones de direcciones nuevas, conserva el historial y los bloqueos vigentes, y registra un aviso como máximo una vez por minuto.
- `firstPacketTimeoutMs` abarca el primer paquete completo, incluida la cabecera PROXY si se usa. `readTimeoutMs` y `writeTimeoutMs` fijan los plazos de lectura y escritura posteriores.
- Con `proxyProtocol` activado, `proxyTrustedCIDRs` indica qué proxies pueden enviar la IP del cliente para aplicar los límites de conexión y baneos. Prueba el login a través del proxy antes de abrir el servidor.
- Limita los intentos de login y aplica la cuota del Account Manager si permites el registro en el juego. Consulta los ajustes de `deploy/config.production.lua` y las indicaciones sobre contraseñas. La cuota rastrea como máximo 65.536 direcciones a la vez; mientras esa tabla esté llena, las direcciones nuevas no pueden crear cuentas hasta que las entradas antiguas salgan de la ventana.
- Si falla el descifrado RSA, esa conexión se cierra. El primer aviso de una dirección se escribe al momento. El mismo fallo en esa dirección se anota en el log como máximo una vez por minuto, y un fallo distinto se anota enseguida.
- Solo en Linux, `--admission-control-socket=/ruta/absoluta` abre un socket Unix de control para las herramientas de despliegue. El directorio del socket debe tener modo `0700` y solo puede conectarse el propio usuario del servidor. Las dos admisiones arrancan cerradas antes de que el servidor acepte tráfico, y la opción está desactivada por defecto. Windows y macOS la rechazan al iniciar, y `--check` también.

## Logs y consola

- `outputLog` en `config.lua`, o `--log=FILE` en la línea de comandos (que prevalece), copia la salida del servidor a un archivo. Un nombre relativo se crea dentro de `logsDirectory`; una ruta que empieza con `/` o con una letra de unidad como `C:` se usa tal cual. Los nombres cortos como `a` o `ab` son válidos, y `otz --check` aplica la misma regla.
- En `outputLog`, un valor vacío, `0`, `false` y `no` apagan el archivo de salida. En la línea de comandos usa `--log=0`, porque un `--log=` vacío conserva el ajuste `outputLog`. Si usabas un archivo llamado literalmente `false`, `no` o `0`, renómbralo o escribe el ajuste como `./false`, `./no` o `./0`.
- Las líneas de la consola empiezan con `[HH:MM:SS]`. Los archivos de log (el de salida y `admin.log`) y los logs de canales de chat empiezan con `[DD/MM/YYYY HH:MM:SS]`, en hora local del servidor de 24 horas y con ceros a la izquierda. Los scripts que leen logs deben interpretar ese formato, por ejemplo `%d/%m/%Y %H:%M:%S`. Las fechas de autoría de los ítems dentro del juego conservan su formato original `D/M/YYYY H:M:S`.
- Las listas de direcciones y puertos del arranque usan coma y espacio. La línea de servidor listo es `>> All systems ready, starting server...`, y el apagado muestra `Preparing to shut down the server...` y luego `... done.` o `... failed.` Actualiza cualquier monitor que busque el texto antiguo de la consola.

## Probar Docker Compose en local

Copia `.env.example` a `.env` (`chmod 600 .env` en Linux/macOS), define `OTZ_DB_PASSWORD` y ejecuta desde la raíz del repositorio en Linux, macOS o Windows (conecta tu cliente 8.60 a `127.0.0.1:7171`):

```bash
docker compose -f docker-compose.local.yml up -d --build
docker compose -f docker-compose.local.yml logs --tail=100
docker compose -f docker-compose.local.yml stop
docker compose -f docker-compose.local.yml down
```

Para usar una imagen publicada sin compilar, define `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` en `.env`, ejecuta `docker compose -f docker-compose.local.yml pull otz` y luego `docker compose -f docker-compose.local.yml up -d --no-build`. Si `.env` ya define `OTZ_IMAGE`, coméntala antes de ejecutar `up -d --build` para evitar reetiquetar localmente la imagen publicada. En equipos Unix, `bash deploy/docker-local.sh` sigue disponible como atajo opcional (conserva `.env.otz-local` junto con sus volúmenes locales).

## Docker Compose (VPS)

### Paso a paso

Usa Docker Compose y una copia del archivo Compose con los puertos en loopback para comprobar la configuración de la VPS antes de hacerla pública. Mantén los dos puertos TCP (inicio de sesión y juego) en loopback (`127.0.0.1`) o bloquéalos en el firewall de red hasta que cambies la contraseña de la [cuenta inicial](#cuenta-inicial-y-cuentas-de-jugadores) o bloquees o elimines esa cuenta.

Copia `.env.example` a `.env` (restringe permisos en Linux/macOS con `chmod 600 .env`) y define `OTZ_PUBLIC_IP=127.0.0.1` y `OTZ_DB_PASSWORD` para esta prueba local. Conecta el cliente a `127.0.0.1`. Copia `docker-compose.yml` a `docker-compose.loopback.yml` y antepone `127.0.0.1:` a los dos puertos de `otz`:

```yaml
    ports:
      - "127.0.0.1:${OTZ_LOGIN_PORT:-7171}:${OTZ_LOGIN_PORT:-7171}/tcp"
      - "127.0.0.1:${OTZ_GAME_PORT:-7172}:${OTZ_GAME_PORT:-7172}/tcp"
```

Comprueba con `docker compose -f docker-compose.loopback.yml config --no-interpolate` que ambos puertos conservan el prefijo literal `127.0.0.1:` (sin interpolar los secretos de `.env`) antes de arrancar:

```bash
docker compose -f docker-compose.loopback.yml config --no-interpolate
docker compose -f docker-compose.loopback.yml up -d --build
docker compose -f docker-compose.loopback.yml ps
docker compose -f docker-compose.loopback.yml logs --tail=100
```

Una vez protegida la cuenta inicial, pon tu IP pública en `OTZ_PUBLIC_IP` en `.env`, aplica las reglas del cortafuegos para `OTZ_LOGIN_PORT` y `OTZ_GAME_PORT` y ejecuta `docker compose up -d` para aplicar la configuración de producción con `docker-compose.yml`.

En `.env`:

| Variable | Para qué sirve |
|---|---|
| `OTZ_PUBLIC_IP` | Dirección anunciada a los clientes (obligatoria). Usa `127.0.0.1` para la prueba local. |
| `OTZ_DB_PASSWORD` | Contraseña del usuario de la base (obligatoria). Entre comillas simples si tiene caracteres especiales. |
| `OTZ_LOGIN_PORT`, `OTZ_GAME_PORT` | Puertos publicados y anunciados al cliente (por defecto `7171` y `7172`). |
| `OTZ_CONFIG_FILE` | Archivo de configuración base. Por defecto: `./config.lua.dist`. Para personalizar, cópialo como `config.lua` y define `OTZ_CONFIG_FILE=./config.lua`. |
| `OTZ_IMAGE` | Etiqueta o digest opcional de una imagen publicada (consulta [Elegir la imagen de OTZ](#elegir-la-imagen-de-otz)). Por defecto: construye `otz:local`. |
| `OTZ_PRODUCTION_CONFIG` | Ruta opcional a un perfil de producción personalizado. Copia `./deploy/config.production.lua` e indica la ruta de tu copia en esta variable del archivo `.env`. |
| `OTZ_GOMEMLIMIT`, `MARIADB_BUFFER_POOL`, `MARIADB_MAX_CONNECTIONS` | Memoria de Go y de MariaDB (consulta la tabla más abajo). |

Los archivos de configuración y el datapack personalizados deben ser legibles por el UID `65532` del contenedor.

### Elegir la imagen de OTZ

Cada versión publica una imagen atestada para `linux/amd64` y `linux/arm64` en `ghcr.io/bitebait/otz`, con etiquetas `vX.Y.Z` y `X.Y.Z` (`latest` avanza automáticamente en versiones estables y las etiquetas de versión nunca se reescriben).

- **Compilación local (por defecto):** `docker compose up -d --build` construye `otz:local` desde este repositorio. No ejecutes `--build` al usar una imagen publicada en `OTZ_IMAGE`, o Docker compilará en local sobre esa etiqueta.
- **Imagen publicada en GHCR:** define `OTZ_IMAGE=ghcr.io/bitebait/otz:vX.Y.Z` (o un digest `ghcr.io/bitebait/otz@sha256:...`) en `.env` ejecuta `docker compose pull otz` y luego `docker compose up -d --no-build`. En producción fija una versión o un digest en lugar de `latest`.

### Qué configura Compose

- **OTZ** carga la configuración base y luego el perfil indicado por `${OTZ_PRODUCTION_CONFIG:-./deploy/config.production.lua}`. Fija la IP pública, los puertos y la base de datos (`mariadb:3306`) en `/etc/otz/config.lua`, monta `./data` y `./mods` en modo de solo lectura y guarda el estado del servidor en el volumen `otz_state`.
- **OTZ** se ejecuta en una imagen mínima con el UID `65532` y un límite de `65535` archivos abiertos. Se reinicia salvo parada manual (`restart: unless-stopped`) y tiene hasta 5 minutos para apagarse (`stop_grace_period: 5m`).
- **OTZ** rota los logs (`max-size: 20m`, `max-file: 5`) y solo publica los puertos de login y juego. Las métricas quedan en la red privada del contenedor.
- **MariaDB** usa una red interna aislada, sin publicar el puerto `3306`. Importa `schemas/mysql.sql` al inicializar un volumen `mariadb_data` vacío. OTZ espera a que la base de datos pase su `healthcheck`.
- **MariaDB** escribe en disco las transacciones confirmadas de inmediato con `innodb_flush_log_at_trx_commit=1`. OTZ guarda los cambios del mundo que siguen en memoria según su propio ciclo. Ajusta la memoria y el límite de conexiones de la base en `.env`.

### Comprobación opcional antes de abrir los puertos

Compose ejecuta las comprobaciones básicas al iniciar OTZ. Para hacer una comprobación por separado, ejecuta `docker compose run --rm otz --check --config=/etc/otz/config.lua`. Conserva la ruta interna de configuración porque `docker compose run` sustituye el comando del servicio.

### Cuenta inicial y cuentas de jugadores

Cuando Compose prepara un volumen vacío de MariaDB, el schema crea la cuenta **Account Manager**. Para probar en local, entra con un cliente 8.60 usando la cuenta `1` y la contraseña `1`. Elige **Account Manager** para crear tu cuenta y tu personaje. Desactivar `accountManager` no elimina la cuenta `1`.

### Usar un sitio web externo para las cuentas (AAC)

Consulta la [tabla de sitios web de cuentas probados](MIGRATION.md#sitios-web-aac) y el [ejemplo completo con MyAAC](INSTALL.md#usar-con-un-sitio-web-de-cuentas-externo-aac).

- Usa la base de OTZ con `schemas/mysql.sql` y dale al AAC un usuario propio en `mariadb:3306`. En el archivo Compose del AAC, declara la red de OTZ con `external: true` y `name: <proyecto>_backend` (usa el nombre real del proyecto Compose de OTZ) y conecta el servicio del AAC a esa red. Mantén el puerto `3306` cerrado al público y sirve el sitio por HTTPS.
- Copia `deploy/config.production.lua` (por ejemplo, a `deploy/config.site.lua`), indícalo en `OTZ_PRODUCTION_CONFIG` dentro de `.env` y aplica los mismos ajustes del ejemplo de [Instalación](INSTALL.md#usar-con-un-sitio-web-de-cuentas-externo-aac): `accountManager = false` y `encryptionType` alineado con el sitio (conservando `bcrypt` si es compatible). Cambia o elimina la cuenta `1`/`1`.
- Consulta el estado en `otz` por `OTZ_LOGIN_PORT` (por defecto, `7171`). Usa un intervalo de consulta igual o superior al `statusTimeout` de OTZ (5 segundos por defecto). OTZ aplica este límite por IP, así que el valor por defecto funciona con las listas públicas que consultan el estado cada minuto. Monta `./data` en modo de solo lectura para que el sitio lea objetos, vocaciones y tramos de experiencia, y alinea los `town_id` con tu mapa.

### Memoria según el tamaño de la VPS

Puntos de partida para un datapack pequeño, los mismos de `.env.example`. Deja margen para el sistema y para el mapa.

| RAM de la VPS | `OTZ_GOMEMLIMIT` | `MARIADB_BUFFER_POOL` | `MARIADB_MAX_CONNECTIONS` |
|---|---|---|---|
| 2 GB | `768MiB` | `192M` | `40` |
| 4 GB | `2048MiB` | `384M` | `60` |
| 8 GB | `4096MiB` | `768M` | `100` |

### Ajustar el límite de memoria de Go

`GOGC` controla cuánto crece el heap entre recolecciones. Un valor menor reduce el uso de memoria a cambio de más CPU. `GOMEMLIMIT` es un límite flexible para la memoria que gestiona Go. Reserva memoria aparte para la base de datos, el sistema operativo y lo que Go no gestiona. Compose pasa `GOGC` si está definida y toma `OTZ_GOMEMLIMIT` como valor alternativo de `GOMEMLIMIT`. El nombre nativo tiene prioridad aunque su valor esté vacío. Cualquiera de las dos variables nativas desactiva el ajuste automático si está definida, incluso con un valor vacío o `off`. Al copiar `.env.example` queda activo `OTZ_GOMEMLIMIT=768MiB`. Coméntalo y deja las dos variables nativas sin definir para usar el ajuste automático. Compose no fija un límite de memoria por defecto.

Sin las dos variables nativas, OTZ ajusta `GOGC` una sola vez después de arrancar si el heap vivo supera 768 MiB. El valor se redondea y queda entre `60` y el valor por defecto de Go, `100` (con 769 MiB todavía da `100`). El ajuste no fija un límite de memoria y conserva el valor al ejecutar `/reload`.

1. Empieza con un límite que encaje en la memoria disponible. Con Compose, define `OTZ_GOMEMLIMIT` en `.env` y aplica el cambio con `docker compose up -d otz`. Con systemd, ejecuta `sudo systemctl edit otz`, añade `Environment=GOMEMLIMIT=768MiB` en `[Service]` y reinicia el servicio. Para una prueba en primer plano, ejecuta `GOMEMLIMIT=768MiB ./otz --config config.lua`. Los ejemplos usan los `768MiB` de la primera fila. Elige el valor que se ajuste a tu equipo. Para ajustar el recolector a mano, usa `Environment=GOGC=80` en systemd o `GOGC=80 ./otz --config config.lua`. Este archivo Compose lee `GOGC`.
2. Mide en el equipo de destino con una copia de tu datapack y la carga de jugadores prevista. Incluye la carga del mapa, los guardados y el cobro de alquileres. Registra los picos de memoria del proceso o contenedor de OTZ y de la base de datos. Consulta [Monitoreo](#monitoreo) para comparar la memoria de Go, la frecuencia de recolección y los intervalos de pausas. Las [pruebas de rendimiento locales](../../CONTRIBUTING.md#local-benchmarks) explican cómo repetir la misma carga.
3. Si el heap vivo se acerca al límite y el recolector actúa más a menudo o las pausas empeoran, sube el límite solo si queda memoria libre en el equipo. Si falta memoria, bájalo en pasos pequeños mientras quede margen por encima del heap vivo. Repite la misma prueba después de cada cambio. Si sigues sin margen, reduce el consumo de otros procesos o amplía la memoria disponible. Cambia un ajuste a la vez. Compara la frecuencia de recolección, las pausas y la CPU en [Monitoreo](#monitoreo), y conserva `GOMEMLIMIT` como límite de seguridad al ajustar a mano.

### Operación

| Tarea | Comando |
|---|---|
| Ver el estado | `docker compose ps` |
| Ver los logs | `docker compose logs --tail=100` |
| Validar configuración | `docker compose run --rm otz --check --config=/etc/otz/config.lua` |
| Detener con guardado completo | Ejecuta `docker compose stop`, espera a que termine (hasta 5 minutos) y comprueba el guardado en el log antes de copiar el estado o sustituir el contenedor. |
| Actualizar | Verifica primero una copia de seguridad (consulta [Actualizar OTZ](UPGRADING.md)) y conserva el volumen de la base de datos. Ejecuta `docker compose up -d --build` para una compilación local, o ejecuta `docker compose pull otz` seguido de `docker compose up -d --no-build` para una imagen publicada en `OTZ_IMAGE`. |

## Linux sin Docker (systemd)

Si instalas OTZ sin Docker, usa una cuenta normal dedicada al servidor (sin root ni `sudo` para iniciar OTZ).

1. Crea un usuario y un grupo para el servicio (por ejemplo, `otz`) y una carpeta de trabajo en la que pueda escribir (`/var/lib/otz` en el ejemplo). Guarda `data/`, `mods/` y la base SQLite existente, si la hay, en esa carpeta. Copia la configuración a `/etc/otz/config.lua` y concede permiso de lectura al usuario del servicio.
2. Instala el ejecutable en `/usr/local/bin/` para usar la unidad de ejemplo.
3. Para crear una base SQLite, copia `schemas/sqlite.sql` a la carpeta de trabajo, manteniendo el directorio `schemas/`. Desde allí, ejecuta `/usr/local/bin/otz --config=/etc/otz/config.lua --init-sqlite` con el usuario del servicio.
4. Copia `deploy/otz.service` a `/etc/systemd/system/otz.service`, ajusta el usuario y las rutas si hace falta y ejecuta `systemctl daemon-reload` como administrador. El ejemplo configura `LimitNOFILE=65535`, `TimeoutStopSec=300s`, `Restart=on-failure`, `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome` y `PrivateTmp`.
5. Si quieres comprobar la configuración, ejecuta `otz --check --config=/etc/otz/config.lua` con el usuario del servicio desde la carpeta de trabajo. Como administrador, activa e inicia el servicio con `systemctl enable --now otz`.

`TimeoutStopSec=300s` da tiempo al guardado. Nunca detengas el servidor con `kill -9`.

## Red y firewall

- Abre a internet solo los puertos de juego (`7171`, `7172`) y el acceso administrativo (SSH con clave).
- **Nunca** expongas `3306` (base de datos) ni el puerto de métricas.
- Mantén `TFS_FORCE_LOOPBACK` desactivado en producción. Sirve solo para pruebas locales.
- Detrás de un proxy o de una protección anti-DDoS que use PROXY protocol v1/v2, activa `proxyProtocol = true` y lista las direcciones del proxy en `proxyTrustedCIDRs`. Sin lista de confianza, el servidor no arranca con `proxyProtocol` activo. Las conexiones reenviadas no acceden a servicios restringidos a loopback.

## Copias de seguridad

En equipos Linux y macOS con Bash, `deploy/backup-safe.sh` requiere GNU coreutils y un directorio de destino con permiso de escritura, además de `sqlite3` para SQLite (`deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite`) o `mariadb` y `mariadb-dump` para MariaDB InnoDB (`deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql`, mediante `BACKUP STAGE`, requiriendo `RELOAD` y acceso de volcado). Para **MySQL**, usa `mysqldump --single-transaction --routines --triggers`. Repetir los ejemplos de Bash siguientes el mismo día sobrescribe el archivo de ese día.

```bash
deploy/backup-safe.sh sqlite  /var/lib/otz/theforgottenserver.s3db   /backups/otz-$(date +%F).s3db
deploy/backup-safe.sh mariadb /etc/otz/backup.cnf forgottenserver /backups/otz-$(date +%F).sql
```

En Docker Compose en Linux, macOS o Windows, detén la pila (`docker compose stop`) para respaldar el volumen sin conexión, o exporta un volcado UTF-8 con `mariadb` activo (un comando por línea, sin `>`):

```bash
docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
docker compose cp mariadb:/tmp/otz.sql ./otz.sql
docker compose exec mariadb rm -f /tmp/otz.sql
```

En Linux/macOS, ejecuta `chmod 600 ./otz.sql` justo después de la copia para que el volcado (incluida la tabla `accounts`) no quede legible por otros usuarios (`0644`).

Pasa el archivo de opciones del cliente (`.cnf`) justo después de `mariadb` para que la contraseña quede fuera de la línea de comandos. Programa la rutina (cron o timer de systemd), guarda copias fuera de la VPS y prueba la restauración de vez en cuando. Haz también una copia de seguridad de la configuración, el mapa, el datapack y los mods, y comprueba el login, el inventario, el depot y el estado de las casas después de cada prueba de restauración.

## Monitoreo

Define `metricsListen = "127.0.0.1:9090"` para activar el servidor HTTP interno:

- `GET /healthz` indica si el servidor responde. Úsalo para monitorizarlo en local.
- `GET /metrics`: métricas en formato Prometheus.
- `pprof` (diagnóstico de CPU y memoria) solo existe con `enablePprof = true`, en una dirección de loopback. Déjalo desactivado, salvo en investigaciones puntuales.
- `tfs_world_save_total` cuenta los guardados del mundo finalizados por `type` (`full`, `shallow`) y `outcome` (`committed`, `rolled_back`, `indeterminate`).
- `tfs_world_save_phase_runs_total` cuenta las ejecuciones y `tfs_world_save_phase_seconds_total` suma los segundos, con las mismas etiquetas `type` y `outcome`, más `phase`.

Con `metricsListen` definido, tres gauges describen las tramas de salida que esperan una escritura en el socket. La trama que se está escribiendo no cuenta. Las tres series aparecen juntas cuando los servicios de red ya están activos. Si todas las colas están vacías, una lectura válida informa tres ceros. Si en ese momento no se puede leer alguna conexión, la lectura omite las tres.

- `tfs_conn_write_queue_frames` Tramas que aún ocupan un lugar en la cola, sumadas entre todas las conexiones.
- `tfs_conn_write_queue_bytes` Su tamaño en el cable, en bytes, sumado entre todas las conexiones.
- `tfs_conn_write_queue_oldest_age_seconds` Antigüedad en segundos de la trama más vieja en cola de cualquier conexión (el máximo, no una suma).

- En una instalación nativa, consulta las métricas en el equipo con `curl -fsS http://127.0.0.1:9090/metrics`. Compara `tfs_go_memory_managed_bytes` y `tfs_go_gc_heap_live_bytes` con el límite efectivo `tfs_go_gc_memory_limit_bytes`. Usa la tasa de `tfs_go_gc_cycles_total` para comparar la frecuencia de recolección. `tfs_go_gc_pause_seconds` publica recuentos acumulados por intervalo y el total para estimar percentiles. Go no proporciona la suma de las pausas de este histograma. Con Compose, el recolector de métricas debe compartir el espacio de red del contenedor de OTZ para consultar su puerto de loopback.
- La tasa de `tfs_go_cpu_gc_seconds_total` estima el tiempo de CPU que consume la recolección de basura. Divide la tasa de `tfs_go_cpu_gc_mark_assist_seconds_total` por la primera para estimar qué parte corresponde a las gorutinas que ayudan en la fase de marcado.
- `tfs_go_gc_scan_bytes` indica la memoria total sujeta a revisión por el recolector. Cada consulta recoge estas cuatro métricas en bytes. Cero es válido y las métricas que no están disponibles se omiten.
- `tfs_go_gc_scan_heap_bytes` indica cuánta memoria del heap está sujeta a examen.
- `tfs_go_gc_scan_stack_bytes` indica cuánta memoria de las pilas se examinó en el ciclo anterior.
- `tfs_go_gc_scan_globals_bytes` indica cuánta memoria de las variables globales está sujeta a examen.
- `tfs_go_sched_latencies_seconds` mide cuánto esperan las gorutinas que ya están listas para ejecutarse. Go ofrece recuentos acumulados por intervalo y un total para estimar percentiles.
- `tfs_dispatch_task_duration_seconds` mide cuánto tardan las tareas de la cola del juego, incluido el trabajo que se ejecuta al terminarlas. El tiempo de espera en cola queda fuera. Los intervalos acumulados empiezan en 0,1 ms y permiten estimar percentiles por debajo de 1 ms. El histograma está activo cuando configuras `metricsListen`, incluso con `slowTickThresholdMs = 0`.

`deploy/grafana-dashboard.json` incluye un panel de ejemplo para Grafana. `slowScriptThresholdMs` y `slowTickThresholdMs` registran en el log los scripts Lua y los ciclos del juego que superen el límite en milisegundos.

En Docker Compose, el puerto de métricas no se publica. En una instalación nativa, consulta las métricas desde fuera de la VPS con un túnel SSH (`ssh -L 9090:127.0.0.1:9090 usuario@vps`) en lugar de abrir el puerto.

## Apagado

Con `SIGTERM` o `Ctrl+C`, OTZ termina las tareas pendientes y guarda jugadores, casas y el mundo antes de salir con código `0` si el guardado se completó o `1` si falló. Espera a que termine el proceso y confirma en el registro que el guardado se completó antes de copiar la base de datos.

### Guardado global diario

Cuando el guardado global diario continúa tras cobrarse los alquileres sin errores, con el guardado ordenado del mundo y el servicio de alquiler activos, OTZ lee los archivos de monstruos mientras los jugadores siguen con el catálogo que ya tienen. Ese catálogo sigue vigente hasta que se aplica la recarga, y el mundo permanece cerrándose hasta entonces. Si el apagado empieza durante una lectura, esa lectura puede terminar. El archivo siguiente no se abre.

## Informes de seguridad

Si ves un posible fallo de seguridad, avisa en privado como indica [SECURITY.md](../../SECURITY.md).
