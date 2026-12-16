# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · **Español** · [Português](README.pt-BR.md)

[Sitio web y docs](https://otzengine.dev/es/) · [Versiones](https://github.com/bitebait/otz/releases/latest) · [Cambios](https://otzengine.dev/es/changelog/) · [Actualización](docs/es/UPGRADING.md) · [config.lua](docs/es/CONFIG.md) · [Compatibilidad](docs/es/COMPATIBILITY.md) · [Benchmarks](https://otzengine.dev/es/compare/) · [Servidor de pruebas (Brasil)](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions)

OTZ es un motor open-source para servidores OpenTibia 8.60 escrito en Go, basado en TFS 0.4. Ejecuta tu datapack, tu base SQL y tu sitio AAC en un único ejecutable independiente (Windows con icono de OTZ, Linux, macOS, Docker) o compila directo desde el código fuente con `go build ./cmd/otz` (sin CMake, Boost ni autotools).

Implementa el protocolo 8.60, la API Lua de TFS 0.4, combate, hechizos, monstruos, NPC, casas y subastas, gremios y guerras, comercio, depot, correo, raids y Cast, junto con integraciones probadas con MyAAC, Gesior2012 y Znote AAC.

## Inicio rápido

Necesitas un cliente 8.60. Para compilar desde el código fuente, instala Git y la versión de Go indicada en [go.mod](go.mod).

### 1. Prueba local limpia (SQLite)

1. Descarga y extrae el paquete para Windows, Linux o macOS desde [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (o compila desde la raíz del repositorio con `go build ./cmd/otz`, `.\build.bat` o `./build.sh`; consulta [Instalación](docs/es/INSTALL.md)).
2. Dentro de la carpeta del paquete extraído, ejecuta `.\otz.exe` (o haz doble clic en `otz.exe`) en Windows, o `./otz` en Linux/macOS, con un usuario normal. OTZ crea `config.lua` a partir de `config.lua.dist` e inicializa `theforgottenserver.s3db` desde `schemas/sqlite.sql` con el mundo inicial de [`data/`](data/README.md). Mantén los puertos TCP `7171`/`7172` privados en el firewall durante pruebas locales, o arranca con `TFS_FORCE_LOOPBACK=1` ([Iniciar con SQLite](docs/es/INSTALL.md#iniciar-con-sqlite)).
3. Conecta tu cliente 8.60 a `127.0.0.1:7171`, entra con cuenta `1` y contraseña `1`, y usa el **Account Manager** para crear tu cuenta y tu personaje.

### 2. Probar en un servidor TFS 0.4 ya existente

1. Copia `data/`, `mods/`, `config.lua` y tu base de datos en una carpeta de prueba (no ejecutes `--init-sqlite` ni importes `schemas/*.sql` sobre una base existente).
2. Apunta `config.lua` a esa base y ejecuta `.\otz.exe --check` (PowerShell) o `./otz --check` (Linux/macOS) para revisar claves de configuración, rutas, tablas SQL usadas por los scripts, sintaxis de Lua y codificación 8.60 sin abrir puertos ni modificar archivos. En Linux, `./otz --check --fix-case` muestra ajustes de mayúsculas en nombres de archivo y pide confirmación antes de renombrar cada uno.
3. Corrige los errores reportados e inicia con `.\otz.exe` o `./otz` para comprobar acceso, guardado y reinicio.

Para levantar OTZ y MariaDB en local con Docker Compose en Linux, macOS o Windows, copia `.env.example` a `.env` (`chmod 600 .env` en Linux/macOS), define `OTZ_DB_PASSWORD` y ejecuta `docker compose -f docker-compose.local.yml up -d --build` desde la raíz del repositorio ([prueba local](docs/es/OPERATIONS.md#probar-docker-compose-en-local) · [guía para VPS](docs/es/OPERATIONS.md#docker-compose-vps)). Las imágenes multiarquitectura (`linux/amd64`, `linux/arm64`) se publican en `ghcr.io/bitebait/otz` ([elegir la imagen](docs/es/OPERATIONS.md#elegir-la-imagen-de-otz)). Con MySQL o MariaDB y un sitio web de cuentas, [Instalación](docs/es/INSTALL.md#usar-con-un-sitio-web-de-cuentas-externo-aac) detalla MyAAC + Gesior Shop System, junto con flujos comprobados para Gesior2012 y Znote AAC.

¿Probaste tu datapack TFS 0.4 con `--check`? Comparte un resumen de 3 líneas (revisión del datapack, sistema/base de datos y resultado de `--check`) en [Discussion #1](https://github.com/bitebait/otz/discussions/1). Si levantas un servidor con OTZ, también puedes listarlo gratis en [otzengine.dev/es/servers/submit/](https://otzengine.dev/es/servers/submit/) únicamente para ayudar al desarrollo con pruebas reales y reportes.

<img src="docs/assets/otz-cli.png" alt="Vista previa del arranque de OTZ con SQLite" width="520">

## Compatibilidad con datapacks

OTZ toma TFS 0.4 `r3777` como referencia de comportamiento y API. Las pruebas de extremo a extremo cubrieron `r3749`, `r3777`, `r3884` y `r3973` en SQLite, `r3777` y `r3884` en MariaDB, y `r3884` en MySQL (modo estricto), además de flujos reales con MyAAC, Gesior2012 y Znote AAC. En `r3749`, quita primero la coma final del archivo original `data/lib/000-constant.lua` (`--check` señala la línea exacta).

Los datapacks OTX2 completos todavía no están validados; prueba tus scripts, base de datos y sitio web juntos en una copia antes de cambiar un servidor activo. Algunas opciones de TFS 0.3.7 y OTX2 (como AutoLoot y reglas de fields para monstruos) quedan opcionales en `config.lua`. Consulta [Compatibilidad](docs/es/COMPATIBILITY.md) o la [guía de compatibilidad en línea](https://otzengine.dev/es/docs/compatibility/) para detalles y límites.

## Principales correcciones sobre TFS 0.4

Junto con las reglas de juego de TFS 0.4, OTZ corrige fallos clásicos heredados del servidor de referencia:

1. **Seguridad:** cierra inyección de código Lua, fallos de escape SQL, desbordamientos de búfer y lecturas de paquetes o mapas malformados.
2. **Objetos y economía:** comercios, compras de casas, transferencias bancarias, correo sin conexión y guerras de gremios se guardan de forma atómica; el cobro de monedas y las compras en NPC validan el pago antes de entregar; los objetos dentro de contenedores eliminados del mapa se rescatan a la casa o al depot al arrancar.
3. **Estabilidad:** recargar vocaciones, `config.lua`, mods o eventos mantiene el servidor estable, con protección ante bucles de NPC o teletransporte y divisiones por cero.
4. **Sanciones, casas y GM:** los baneos verifican el personaje guardado, las listas y camas de casas revalidan permisos al editarse o usarse, los objetivos invisibles y los GM en modo fantasma siguen ocultos, y Admin exige cifrado y acceso local.
5. **Base de datos, comandos y acentos 8.60:** escribe lotes completos en MySQL, corrige ventanas de 24 horas de frags, `/attr`, `/reload mods`/`all`, crea `logs/talkactions/` automáticamente y muestra acentos limpios en clientes 8.60 oficiales (`clientEncoding = "latin1"`).

Consulta la tabla completa de [correcciones heredadas de TFS 0.4](docs/es/COMPATIBILITY.md#correcciones-heredadas-de-tfs-04).

## Por qué Go

- **Un solo binario, compilación simple:** compila en un ejecutable estático con `go build ./cmd/otz` (sin CMake, Boost ni autotools). Los paquetes publicados incluyen sumas `SHA256SUMS.txt` y atestaciones de compilación de GitHub.
- **Seguridad de memoria y concurrencia predecible:** una cola ordenada de escritor único con recuperación ante fallos aísla el estado del juego y de Lua de la red, evitando caídas por corrupción de memoria y manteniendo paquetes modulares.
- **Diagnóstico y operación integrados:** `--check` de solo lectura, apagado limpio con guardado completo del mundo, `/healthz` y `/metrics` (Prometheus) opcionales en loopback, registros de scripts y ticks lentos, Admin y Manager locales, contraseñas opcionales con `bcrypt`, PROXY protocol v1/v2, límites por IP, Docker Compose, unidad `systemd` endurecida y script de respaldo en línea.
- **Verificable desde un clon limpio:** comprueba cambios en local con `go test ./...`, `-race`, `-tags=tfsassert` y `81` objetivos de fuzzing nativos en Go que cubren protocolo, mapa, objetos, Lua y persistencia.

<details>
<summary>Detalles de CLI, ejecución y compatibilidad</summary>

- **Ruta SQLite personalizada y opciones de CLI:** copia `config.lua.dist` a `config.lua`, ajusta `sqlFile` y ejecuta `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Las opciones con valor aceptan `--opción VALOR` y `--opción=VALOR` (usa la forma separada si el valor contiene `=`). Consulta `./otz --help` y [Operación](docs/es/OPERATIONS.md#opciones-de-línea-de-comandos).
- **Eficiencia y GC automático:** guardado selectivo de casas, preparación de XML de monstruos fuera de la cola durante el guardado global diario, decaimiento de objetos acotado por pasada y ajuste único automático de GC en heaps grandes cuando `GOGC` y `GOMEMLIMIT` no están definidos.
- **Campos extra de `r3884`, Cast y `/metrics`:** `items.xml` lee `pickupable`, `text` y `date`; `config.lua.dist` activa Cast (`enableCast = true`) y `displayPlayersLogging = true`; `/metrics` opcional expone duración de guardados, profundidad y edad de la cola de escritura, rechazos de admisión y métricas del runtime (ver [Operación](docs/es/OPERATIONS.md)).

</details>

## Documentación

- [Instalación](docs/es/INSTALL.md): paquetes listos, `go build ./cmd/otz`, MySQL/MariaDB y ejemplo con sitio web de cuentas (AAC).
- [Migración](docs/es/MIGRATION.md): pruebas de una copia TFS 0.4 u OTX2, claves de texto en storage, funciones opcionales y sitios AAC.
- [Operación](docs/es/OPERATIONS.md): Docker Compose, systemd, límites de conexión, `antiPushDelay`, logs, copias de seguridad, monitoreo y el [guardado global diario](docs/es/OPERATIONS.md#guardado-global-diario).
- [Compatibilidad](docs/es/COMPATIBILITY.md): revisiones probadas, correcciones heredadas de TFS 0.4, AAC, codificación de texto y límites actuales.
- [Actualización](docs/es/UPGRADING.md) y [referencia de `config.lua` (318 claves)](docs/es/CONFIG.md): pasos de actualización entre versiones, rollback y todas las claves de configuración.
- [Contribuir](CONTRIBUTING.md): arquitectura, pruebas, mediciones locales y pull requests. Fallos de seguridad: [SECURITY.md](SECURITY.md).

[Todas las guías e idiomas](docs/README.md)

## Desarrollo con agentes de IA

Los agentes de código pueden leer [AGENTS.md](AGENTS.md) (importado también por [CLAUDE.md](CLAUDE.md)) junto con [CONTRIBUTING.md](CONTRIBUTING.md) para consultar la estructura del repositorio, los comandos de compilación y prueba desde un clon limpio, las reglas de arquitectura y los criterios de compatibilidad. Revisa todo el código generado y ejecuta las verificaciones en local antes de abrir un pull request.

## Estado del proyecto

OTZ está en desarrollo activo con apoyo de IA, validado con pruebas automáticas (incluido `-race`) y uso real con datapacks TFS 0.4 y sitios AAC. Reviso de forma constante el motor y el comportamiento del servidor para encontrar fallos y preparar correcciones para las próximas versiones; al ser un proyecto de una sola persona, a veces puede haber retrasos, pero hago todo lo posible por mantenerlo y mejorarlo.

## Créditos y licencia

OTZ se basa en OpenTibia, TFS 0.4 r3777 (Fir3element) y las comunidades OTX/TFS. Consulta [NOTICE](NOTICE) para ver las dependencias y atribuciones completas.

Distribuido bajo la licencia [GPL-3.0-or-later](LICENSE).

OTZ es un proyecto open-source independiente, sin afiliación ni respaldo de CipSoft GmbH. *Tibia* es una marca registrada de CipSoft GmbH. Este repositorio no distribuye el cliente oficial, sprites, gráficos ni mapas.
