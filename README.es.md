# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · **Español** · [Português](README.pt-BR.md)

[Sitio web y docs](https://otzengine.dev/es/) · [Versiones](https://github.com/bitebait/otz/releases/latest) · [Cambios](https://otzengine.dev/es/changelog/) · [Compatibilidad](docs/es/COMPATIBILITY.md) · [Servidor público de pruebas](https://test.otzengine.dev) · [Discussions](https://github.com/bitebait/otz/discussions) · [Benchmarks](https://otzengine.dev/es/compare/)

**Ejecuta tu servidor TFS 0.4 en un motor moderno en Go.** OTZ es un nuevo motor de servidor OpenTibia 8.60 escrito en Go, basado en TFS 0.4. Trae tu datapack, tu base SQL y tu sitio AAC en un único ejecutable para Windows (con icono de OTZ), Linux y macOS, sin compilador C++, Boost ni autotools.

Implementa el protocolo 8.60, la API Lua de TFS 0.4, combate, hechizos, monstruos, NPC, casas y subastas, gremios y guerras, comercio, depot, correo, raids y Cast, junto con integraciones probadas con MyAAC, Gesior2012 y Znote AAC.

## Inicio rápido

Necesitas un cliente 8.60. Para compilar desde el código fuente, instala Git y la versión de Go indicada en [go.mod](go.mod).

### 1. Prueba local limpia (SQLite)

1. Descarga y extrae el paquete para Windows, Linux o macOS desde [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (o compila desde la raíz del repositorio con `.\build.bat` en Windows o `./build.sh` en Linux/macOS; consulta [Instalación](docs/es/INSTALL.md)).
2. Mantén los puertos TCP `7171`/`7172` privados en el firewall o arranca con `TFS_FORCE_LOOPBACK=1` ([Iniciar con SQLite](docs/es/INSTALL.md#iniciar-con-sqlite)). Ejecuta `.\otz.exe` (o haz doble clic en `otz.exe`) en Windows, o `./otz` en Linux/macOS, con un usuario normal. En una carpeta limpia, OTZ crea `config.lua` a partir de `config.lua.dist` e inicializa `theforgottenserver.s3db` con el mundo mínimo inicial incluido en [`data/`](data/README.md) (una ciudad, zona de aparición y Account Manager para pruebas locales).
3. Conecta tu cliente 8.60 a `127.0.0.1:7171`, entra con cuenta `1` y contraseña `1`, y usa el **Account Manager** para crear tu cuenta y tu personaje.

### 2. Probar en un servidor TFS 0.4 ya existente

1. Copia `data/`, `mods/`, `config.lua` y tu base de datos en una carpeta de prueba (no ejecutes `--init-sqlite` ni importes `schemas/*.sql` sobre una base existente).
2. Apunta `config.lua` a esa base y ejecuta `.\otz.exe --check` (Windows PowerShell) o `./otz --check` (Linux/macOS) para revisar claves de configuración, rutas, tablas SQL usadas por los scripts, sintaxis de Lua y codificación 8.60 sin abrir puertos ni modificar archivos. En Linux, `./otz --check --fix-case` muestra ajustes de mayúsculas en nombres de archivo y pide confirmación antes de renombrar cada uno.
3. Corrige los errores reportados e inicia con `.\otz.exe` o `./otz` para comprobar acceso, guardado y reinicio.

Para levantar OTZ y MariaDB en local con Docker Compose, ejecuta `bash deploy/docker-local.sh` desde la raíz del repositorio ([prueba local](docs/es/OPERATIONS.md#probar-docker-compose-en-local) · [guía para VPS](docs/es/OPERATIONS.md#docker-compose-vps)). Las imágenes multiarquitectura (`linux/amd64`, `linux/arm64`) se publican en `ghcr.io/bitebait/otz` ([elegir la imagen](docs/es/OPERATIONS.md#elegir-la-imagen-de-otz)). Con MySQL o MariaDB y un sitio web de cuentas, [Instalación](docs/es/INSTALL.md#usar-con-un-sitio-web-de-cuentas-externo-aac) detalla la configuración probada de MyAAC + Gesior Shop System, junto con flujos comprobados para Gesior2012 y Znote AAC.

¿Probaste tu datapack TFS 0.4 con `--check`? Comparte un resumen de 3 líneas (revisión del datapack, sistema/base de datos y resultado de `--check`) en [Discussion #1](https://github.com/bitebait/otz/discussions/1). Usa **Watch -> Releases only** o **Star** para seguir nuevas versiones.

<img src="docs/assets/otz-cli.png" alt="Vista previa del arranque de OTZ con SQLite" width="520">

## Compatibilidad con datapacks

OTZ toma TFS 0.4 `r3777` como referencia de comportamiento y API, con `1.499` de `1.500` elementos registrados implementados (`77` opcodes 8.60 de entrada y `139` de salida, `399` funciones de la API Lua, `234` claves de `config.lua` y `31` tablas SQL; solo queda fuera el `ProtocolHTTP` heredado y sin uso). Las pruebas cubrieron `r3749`, `r3777`, `r3884` y `r3973` en SQLite, `r3777` y `r3884` en MariaDB 11, y `r3884` en MySQL 8 (modo estricto). En `r3749`, quita primero la coma final del archivo original `data/lib/000-constant.lua`.

Los datapacks OTX2 completos aún no están validados; prueba tus scripts, base de datos y sitio web juntos antes de migrar un servidor activo. Las funciones adicionales de TFS 0.3.7 y OTX2 (como AutoLoot o reglas de fields para monstruos) permanecen opcionales en `config.lua`. Consulta [Compatibilidad](docs/es/COMPATIBILITY.md) para ver el detalle por revisión y los límites actuales.

## Correcciones clave sobre TFS 0.4

Además de mantener las reglas de juego de TFS 0.4, OTZ corrige fallos clásicos heredados del servidor de referencia:

1. **Seguridad:** cierra inyecciones de código Lua, fallos de escape SQL, desbordamientos de búfer y lecturas de paquetes o mapas malformados.
2. **Objetos y economía:** los intercambios, ventas de casas, transferencias bancarias, correo sin conexión y guerras de gremios se guardan de forma atómica; la retirada de monedas y las compras en NPC validan el pago antes de entregar; los objetos dentro de contenedores eliminados del mapa se rescatan a la casa o al depot al iniciar.
3. **Estabilidad:** recargar vocaciones, `config.lua`, mods o eventos se mantiene seguro, con protecciones contra bucles de NPC o teletransporte y divisiones por cero.
4. **Bloqueos, casas y GM:** los bloqueos verifican el personaje guardado en la base de datos, las listas de casa y camas vuelven a comprobar permisos al editar o usar, los objetivos invisibles y los GM en modo fantasma permanecen ocultos, y Admin exige cifrado y acceso local.
5. **Base de datos, comandos y acentos 8.60:** escribe lotes completos en MySQL, corrige las ventanas de frags de 24 h, `/attr`, `/reload mods`/`all`, crea `logs/talkactions/` automáticamente y muestra acentos limpios en clientes oficiales 8.60 (`clientEncoding = "latin1"`).

Consulta la tabla resumen completa de [correcciones heredadas de TFS 0.4](docs/es/COMPATIBILITY.md#correcciones-heredadas-de-tfs-04).

## Por qué Go

- **Binario único y compilación sencilla:** escrito en Go puro, compila en un ejecutable estático usando solo Go, sin Boost, autotools ni librerías externas. Los paquetes listos para usar incluyen sumas `SHA256SUMS.txt` y atestaciones de compilación en GitHub.
- **Seguridad de memoria y concurrencia predecible:** una cola ordenada de escritor único con recuperación ante fallos aísla el estado del juego y de Lua de la red, evitando caídas por corrupción de memoria y manteniendo paquetes modulares fáciles de leer y ampliar.
- **Diagnóstico y operación integrados:** `--check` de solo lectura, apagado limpio con guardado completo del mundo, `/healthz` y `/metrics` (Prometheus) opcionales en loopback, registros de scripts y ticks lentos, Admin y Manager solo locales, contraseñas opcionales con `bcrypt`, PROXY protocol v1/v2, límites de conexiones y paquetes por IP, Docker Compose, servicio `systemd` reforzado y script de copia de seguridad en línea.
- **Listo para probar desde un clon limpio:** valida cambios en local con `go test ./...`, verificación de concurrencia de Go (`-race`), `-tags=tfsassert` y `81` pruebas de fuzzing nativas en Go para protocolo, mapas, ítems, Lua y persistencia.

<details>
<summary>Detalles del CLI, tiempo de ejecución y compatibilidad</summary>

- **Ruta SQLite personalizada y opciones del CLI:** copia `config.lua.dist` a `config.lua`, ajusta `sqlFile` y ejecuta `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`). Ejecuta `./otz --help` para ver todas las opciones: las opciones con valor admiten `--opción VALOR` y `--opción=VALOR` (si el valor contiene `=`, usa la forma separada como `--config profiles/a=b.lua`). Los scripts de compilación aceptan `VERSION` para incrustar una versión de lanzamiento; colores, archivo de PID e idioma de sugerencias de `--check` están en [Operación](docs/es/OPERATIONS.md#opciones-de-línea-de-comandos).
- **Eficiencia y ajuste automático de GC:** OTZ simplifica el movimiento entre casillas, la lectura del área visible por bloques, la búsqueda indexada de hechizos instantáneos, la reserva de tablas Lua y los plazos de lectura durante ráfagas de red. Cuando no se definen `GOGC` ni `GOMEMLIMIT`, OTZ ajusta el recolector una vez tras el arranque para heaps grandes.
- **Campos extra de `r3884` y opciones de consola:** `items.xml` lee `pickupable`, `text` y `date` (los objetos heredan el texto y la fecha de su tipo si faltan, y borrar el texto de un objeto editable lo mantiene vacío tras guardar y recargar). El modo espectador Cast viene activo en `config.lua.dist` (`enableCast = true`), y `displayPlayersLogging = true` escribe las entradas y salidas de jugadores en la consola.
- **Registros de admisión y visibilidad en `/metrics`:** un fallo de RSA cierra la conexión de inmediato y limita avisos repetidos de la misma dirección a una vez por minuto. Con `/metrics` activo, se exponen recuentos y duraciones de guardados del mundo por tipo y resultado, junto con totales y antigüedad de la cola de escritura (ver [Operación](docs/es/OPERATIONS.md)).

</details>

## Documentación

- [Instalación](docs/es/INSTALL.md): paquetes listos para usar, compilación desde el código fuente, MySQL/MariaDB y ejemplo de sitio de cuentas (AAC).
- [Migración](docs/es/MIGRATION.md): pruebas de un servidor TFS 0.4 u OTX2, claves de texto del almacenamiento, funciones opcionales e integración con AAC.
- [Operación](docs/es/OPERATIONS.md): Docker Compose, systemd, límites de conexión, intervalo opcional para mover ítems (`antiPushDelay`), logs, copias de seguridad, monitoreo y el [guardado global diario](docs/es/OPERATIONS.md#guardado-global-diario).
- [Compatibilidad](docs/es/COMPATIBILITY.md): revisiones probadas, tabla de correcciones heredadas de TFS 0.4, sitios de cuentas, codificación de texto y límites conocidos.
- [Contribuir](CONTRIBUTING.md): arquitectura, pruebas, mediciones locales y pull requests. Reporta vulnerabilidades en privado vía [SECURITY.md](SECURITY.md).

[Todas las guías e idiomas](docs/README.md)

## Desarrollo con agentes de IA

Los agentes de código pueden leer [AGENTS.md](AGENTS.md) (también importado desde [CLAUDE.md](CLAUDE.md)) junto con [CONTRIBUTING.md](CONTRIBUTING.md) para consultar la estructura del repositorio, los comandos de compilación y pruebas tras clonar, las reglas de arquitectura y los criterios de compatibilidad. Revisa todo el código generado y ejecuta las comprobaciones en local antes de abrir un pull request.

## Créditos y licencia

OTZ se apoya en el trabajo de OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element y las comunidades de OTX y TFS. Consulta [NOTICE](NOTICE) para ver las dependencias y atribuciones completas.

Distribuido bajo licencia [GPL-3.0-or-later](LICENSE).

OTZ es un proyecto open-source independiente, sin relación ni respaldo de CipSoft GmbH. *Tibia* es una marca registrada de CipSoft GmbH. Este repositorio no distribuye el cliente oficial, sprites, gráficos ni mapas.
