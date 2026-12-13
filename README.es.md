# OTZ

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/otz-logo-dark.svg">
  <img src="docs/assets/otz-logo-light.svg" alt="OTZ Engine · Go" width="212">
</picture>

[English](README.md) · **Español** · [Português](README.pt-BR.md)

OTZ es un motor de servidor OpenTibia 8.60 escrito en Go para datapacks de TFS 0.4. Implementa el protocolo 8.60, la API Lua de TFS 0.4, combate, hechizos, monstruos, NPC, casas y subastas, gremios y guerras, intercambios, depot, correo, raids y Cast en un único ejecutable independiente, sin necesidad de compilar en C++.
OTZ está en desarrollo activo. Ya ejecuta datapacks probados de TFS 0.4 y tiene integraciones validadas con sitios web externos de cuentas (AAC). Los servidores personalizados y los casos particulares aún pueden presentar fallos. La comunidad puede ayudar probando, reportando errores y contribuyendo al proyecto.

## Inicio rápido

Necesitas un cliente 8.60. Para compilar desde el código fuente, instala Git y la versión de Go indicada en [go.mod](go.mod).

### 1. Prueba limpia (desde cero, con SQLite)

1. Descarga y extrae el paquete para Windows, Linux o macOS desde [GitHub Releases](https://github.com/bitebait/otz/releases/latest) (consulta las notas de la versión para avisos de configuración), o compila en la raíz del repositorio con `./build.sh` (Linux/macOS) o `.\build.bat` (Windows). Ambos scripts muestran el avance de la compilación. El ejecutable de Windows incluye el icono de OTZ. Define `VERSION` para incluir una versión de lanzamiento (consulta [Instalación](docs/es/INSTALL.md)).
2. Bloquea el acceso externo a los puertos de inicio de sesión y de juego antes del primer arranque. Ejecuta `./otz` (Linux/macOS) o `.\otz.exe` / doble clic en `otz.exe` (Windows) con un usuario normal para crear `config.lua` a partir de `config.lua.dist` y la base de datos SQLite (`theforgottenserver.s3db`) si no existen.
3. Conecta tu cliente 8.60 a `127.0.0.1:7171`, entra con cuenta `1` y contraseña `1`, y usa el **Account Manager** para crear tu cuenta y tu personaje.

Si prefieres otro nombre de archivo SQLite, copia `config.lua.dist` a `config.lua`, ajusta `sqlFile` y ejecuta `./otz --init-sqlite local.s3db` (`.\otz.exe --init-sqlite local.s3db`).

Ejecuta `./otz --help` para ver todas las opciones. Las opciones con valor admiten `--opción VALOR` y `--opción=VALOR`. Si el valor contiene `=`, usa la forma separada (`--config profiles/a=b.lua`). Los colores, el archivo de PID y el idioma de las sugerencias de `--check` están en [Operación](docs/es/OPERATIONS.md#opciones-de-línea-de-comandos).

### 2. Probar en un servidor TFS 0.4 ya existente

1. Trabaja siempre sobre una copia de `data/`, `mods/`, `config.lua` y tu base de datos. No importes `schemas/*.sql` encima de una base con datos ni ejecutes `--init-sqlite` sobre esa copia.
2. Apunta la copia de `config.lua` a la base de datos copiada y ejecuta `./otz --check` (`.\otz.exe --check`). Comprueba las claves de configuración, rutas, tablas SQL usadas por los scripts, sintaxis de Lua y codificación de texto, y consulta la base en modo de solo lectura sin abrir puertos del servidor ni modificar datos.
3. Corrige los errores que aparezcan e inicia la copia con `./otz` (`.\otz.exe`) para comprobar el acceso, el guardado y el reinicio antes de migrar un servidor en producción.

Para probar Docker Compose en local, ejecuta `bash deploy/docker-local.sh` desde la raíz del repositorio. Consulta la [configuración local](docs/es/OPERATIONS.md#probar-docker-compose-en-local) o la [guía para VPS](docs/es/OPERATIONS.md#docker-compose-vps). Las imágenes de cada versión para `linux/amd64` y `linux/arm64` se publican en `ghcr.io/bitebait/otz` ([elegir la imagen](docs/es/OPERATIONS.md#elegir-la-imagen-de-otz)). Si usas un sitio web de cuentas con MySQL o MariaDB, la [guía de instalación](docs/es/INSTALL.md#usar-con-un-sitio-web-de-cuentas-externo-aac) explica cómo configurar MyAAC, probado de principio a fin con Gesior Shop System. Con Gesior2012 y Znote AAC se comprobaron algunos flujos y los esquemas de base de datos.

## Compatibilidad con datapacks

OTZ toma TFS 0.4 `r3777` como referencia de comportamiento y API, con `1.499` de `1.500` elementos registrados implementados (incluidos `77` opcodes 8.60 de entrada y `139` de salida, `399` funciones de la API Lua, `234` claves de `config.lua` y `31` tablas SQL; solo queda fuera el `ProtocolHTTP` heredado y desactivado). Las pruebas cubrieron los datapacks `r3749`, `r3777`, `r3884` y `r3973` en SQLite, `r3777` y `r3884` en MariaDB 11, y `r3884` en MySQL 8 (modo estricto). Si usas `r3749`, quita la coma final del archivo original `data/lib/000-constant.lua` en una copia del datapack.

OTZ lee `pickupable`, `text` y `date` de las definiciones de objetos de `r3884`. Si el objeto no tiene texto o fecha propios, hereda los de su tipo. Si borras el texto de un objeto editable, seguirá vacío al guardar y volver a cargar.

El modo espectador Cast viene activado en `config.lua.dist` (`enableCast = true`). Con `displayPlayersLogging = true`, la consola del servidor escribe las líneas de entrada y salida de los jugadores. Las funciones adicionales de TFS 0.3.7 y OTX2 (como AutoLoot o reglas de fields para monstruos) permanecen opcionales en `config.lua`. Consulta los detalles por revisión, notas para scripts personalizados y alcance actual en [Compatibilidad](docs/es/COMPATIBILITY.md).

## Principales correcciones heredadas de TFS 0.4

Además de conservar las reglas de juego de TFS 0.4, OTZ corrige fallos conocidos heredados del servidor original:

1. **Seguridad:** corrige la inyección de código Lua, los fallos de escape SQL, desbordamientos de búfer y lecturas de paquetes o mapas malformados.
2. **Objetos y economía:** intercambios, casas, banco, correo offline y guerras se guardan de forma atómica; los cobros de oro y compras en NPC validan el pago antes de entregar nada; los objetos en contenedores retirados del mapa se rescatan a la casa o depot al arrancar.
3. **Estabilidad:** recargar vocaciones, `config.lua`, mods o eventos no tumba el servidor, con protecciones frente a bucles de NPC o teletransporte y divisiones por cero.
4. **Baneos, casas y GMs:** los baneos validan el personaje guardado en la base, las listas de casa y camas vuelven a comprobar permisos al editar o acostarse, las criaturas invisibles y GMs en *ghost mode* permanecen ocultos, y Admin exige cifrado y acceso local.
5. **Base de datos, comandos y acentos 8.60:** escribe lotes completos en MySQL, corrige la ventana de frags de 24 h, `/attr`, `/reload mods`/`all`, crea `logs/talkactions/` automáticamente y muestra acentos limpios en clientes oficiales 8.60 (`clientEncoding = "latin1"`).

Consulta la tabla completa de [correcciones heredadas de TFS 0.4](docs/es/COMPATIBILITY.md#correcciones-heredadas-de-tfs-04).

## Por qué Go

- **Binario único y compilación directa.** El código Go puro (`CGO_ENABLED=0`) se compila en un ejecutable estático con solo instalar Go, sin Boost, autotools ni bibliotecas externas. Los paquetes listos para usar incluyen sumas SHA-256 y una atestación de compilación.
- **Seguridad de memoria y concurrencia predecible:** una cola ordenada de un solo escritor con recuperación ante fallos aísla el estado del juego y de Lua de la red, evitando caídas por corrupción de memoria y manteniendo paquetes modulares fáciles de leer y modificar.
- **Eficiencia en tiempo de ejecución:** OTZ usa la versión estable de Go, simplifica el movimiento entre casillas, la lectura del área visible por bloques, la búsqueda indexada de hechizos instantáneos y la reserva de espacio para tablas Lua, y actualiza con menos frecuencia los plazos de lectura durante las ráfagas de paquetes. Si no defines `GOGC` ni `GOMEMLIMIT`, OTZ ajusta el recolector una vez tras el arranque cuando el heap es grande.
- **Preparado para probar y hacer fuzzing en local:** valida cambios desde un clon limpio con `go test ./...`, detección de condiciones de carrera (`-race`), `-tags=tfsassert` y `81` objetivos de fuzzing nativos en Go para protocolo, mapas, ítems, Lua y persistencia.
- **Comprobaciones de arranque y diagnóstico completo:** al arrancar, OTZ comprueba la configuración y las rutas, abre la base de datos y puede crear la base SQLite predeterminada. Usa `--check` para un diagnóstico completo en modo de solo lectura que incluye la sintaxis de Lua, las tablas SQL usadas por los scripts y la codificación de texto de 8.60. Muestra los problemas del datapack con el archivo y, cuando se conocen, la línea o la posición en bytes.
  En una terminal interactiva de Linux, `--check --fix-case` muestra los cambios de mayúsculas y minúsculas en los nombres de archivo del datapack y pide confirmación para cada uno.
- **Seguridad y admisión:** Admin y Manager limitados a acceso local, además de contraseñas opcionales con `bcrypt` y actualización automática al entrar, soporte de PROXY protocol v1/v2 solo desde proxies de confianza y límites de conexiones y paquetes por IP/sesión. Un fallo de RSA cierra la conexión, y los avisos repetidos de la misma dirección se anotan en el log como máximo una vez por minuto (ver [Operación](docs/es/OPERATIONS.md)).
- **Operación diaria:** apagado limpio con guardado completo del mundo, `/healthz` y `/metrics` (Prometheus), opcionales y limitados a loopback por defecto en el perfil de producción, registros de scripts y ticks lentos, además de Docker Compose, servicio `systemd` aislado y script de copia de seguridad en línea. En `/metrics` puedes consultar el número de guardados del mundo y su duración por tipo y resultado, además de la cola de escritura (tramas y bytes sumados entre conexiones, antigüedad de la trama más vieja y ceros si está vacía).

<img src="docs/assets/otz-cli.png" alt="Vista previa del arranque de OTZ con SQLite" width="520">

## Documentación

- [Instalación](docs/es/INSTALL.md): paquetes listos para usar, compilación desde el código fuente, MySQL/MariaDB y ejemplo de sitio de cuentas (AAC).
- [Migración](docs/es/MIGRATION.md): pruebas en una copia de tu servidor TFS 0.4 u OTX2, claves de texto del almacenamiento, funciones opcionales e integración con AAC.
- [Operación](docs/es/OPERATIONS.md): Docker Compose, systemd, límites de conexión, intervalo opcional para mover ítems (`antiPushDelay`), logs, copias de seguridad, monitorización, comprobaciones de cola en loopback y el [guardado global diario](docs/es/OPERATIONS.md#guardado-global-diario).
- [Compatibilidad](docs/es/COMPATIBILITY.md): revisiones probadas, tabla de correcciones heredadas de TFS 0.4, sitios de cuentas, codificación de texto y límites conocidos.
- [Contribuir](CONTRIBUTING.md): arquitectura, pruebas, mediciones locales y pull requests. Para informar de vulnerabilidades en privado, usa [SECURITY.md](SECURITY.md).

[Todas las guías e idiomas](docs/README.md)

## Desarrollo con agentes de IA

Los agentes de código pueden leer [AGENTS.md](AGENTS.md) (también importado desde [CLAUDE.md](CLAUDE.md)) junto con [CONTRIBUTING.md](CONTRIBUTING.md) para consultar la estructura del repositorio, los comandos de compilación y pruebas tras clonar, las reglas de arquitectura y los criterios de compatibilidad.

Revisa todo el código generado por el agente y ejecuta las comprobaciones en local antes de abrir un pull request.

## Créditos y licencia

OTZ se apoya en el trabajo de OpenTibia, The Forgotten Server 0.4 (`r3777`), Fir3element y las comunidades de OTX y TFS. Consulta [NOTICE](NOTICE) para ver las dependencias y atribuciones completas.

Distribuido bajo licencia [GPL-3.0-or-later](LICENSE).

OTZ es un proyecto open-source independiente, sin relación ni respaldo de CipSoft GmbH. *Tibia* es una marca registrada de CipSoft GmbH. Este repositorio no distribuye el cliente oficial, sprites, gráficos ni mapas.
