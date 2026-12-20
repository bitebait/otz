# Migrar un servidor TFS 0.4 u OTX2 a OTZ

[English](../en/MIGRATION.md) · **Español** · [Português](../pt-BR/MIGRATION.md)

OTZ sigue TFS 0.4 (`r3777` como referencia de API, con cuatro revisiones probadas en [Compatibilidad](COMPATIBILITY.md#datapacks-de-tfs-04)). Prueba tu datapack y tu base de datos en una **copia** antes de migrar un servidor en producción y revisa las [protecciones integradas](COMPATIBILITY.md#estabilidad-y-protecciones-integradas).

Si vienes de OTX2, prepara una copia de su schema original y del datapack. Revisa [qué se ha probado](COMPATIBILITY.md#otx2-y-tfs-037) antes de mover los datos del servidor en producción.

## Resumen de la migración

1. **Copiar.** Detén el servidor y pausa los cambios desde la web. Haz una copia de seguridad de la base, `config.lua`, `data/` y `mods/` y restáurala en un entorno de pruebas separado.
2. **Comprobar.** Configura `sqlType` y las credenciales de la copia en `config.lua`. Ejecuta `./otz --check --config config.lua`, corrige los errores y revisa los avisos.
3. **Iniciar y probar.** Ejecuta `./otz --config config.lua` y entra con un cliente 8.60. Guarda, detén el servidor, vuelve a iniciarlo y prueba tu sitio web.

> **Importa `schemas/mysql.sql` y `schemas/sqlite.sql` solo si la base es nueva y está vacía.** Crean las tablas y la cuenta inicial `1`.

¿Ya usas OTZ y vas a actualizar de versión? Sigue [Actualizar OTZ](UPGRADING.md) para el paso a paso de actualización y reversión.

## Preparar y validar una copia

1. Con el juego detenido y los cambios de la web en pausa, haz una copia de seguridad de la base, la configuración, el datapack y los mods. En Linux/macOS con Bash, usa `deploy/backup-safe.sh mariadb CLIENT.cnf DATABASE DEST.sql` para MariaDB InnoDB o `deploy/backup-safe.sh sqlite SOURCE.sqlite DEST.sqlite` para SQLite (tras completar cualquier checkpoint WAL pendiente). Para MySQL, usa `mysqldump --single-transaction --routines --triggers`; en Docker Compose en Linux, macOS o Windows, detén la pila (`docker compose stop`) para respaldar el volumen sin conexión, o exporta un volcado UTF-8 con `mariadb` activo (un comando por línea, sin `>`):

   ```bash
   docker compose exec mariadb mariadb-dump --single-transaction --routines --triggers --result-file=/tmp/otz.sql -u otz -p forgottenserver
   docker compose cp mariadb:/tmp/otz.sql ./otz.sql
   docker compose exec mariadb rm -f /tmp/otz.sql
   ```

   En Linux/macOS, ejecuta `chmod 600 ./otz.sql` justo después de la copia para que el volcado (incluida la tabla `accounts`) no quede legible por otros usuarios (`0644`).
2. Restaura la copia en un entorno de pruebas. Usa la carpeta del servidor como directorio de trabajo y mantén `config.lua`, `data/` y `mods/` donde corresponde. Copia el mapa con sus archivos de casas y spawns. Crea una carpeta `mods/` vacía si no usas mods. Parte de tu configuración actual y compárala con `config.lua.dist` (consulta [referencia de config.lua](CONFIG.md)). Revisa las extensiones Lua locales de las que depende tu datapack.
3. Configura la base de pruebas con los ajustes de abajo. Desde la carpeta de pruebas, ejecuta `./otz --check --config config.lua` (`.\otz.exe --check --config config.lua` en PowerShell) para revisar la copia antes de iniciarla. Lee los avisos aunque la revisión pase. Una tabla que falte puede corresponder a una función Lua opcional o a un complemento de la web. El informe indica el archivo y la línea cuando puede localizarlos.

   Como Linux distingue entre mayúsculas y minúsculas en las rutas, al migrar un datapack desde Windows comprueba que las referencias en los archivos XML y los scripts coincidan con los nombres en disco, igual que con TFS 0.4. Antes de arrancar, ejecuta `./otz --check` y corrige en la copia las rutas que el informe marque como no encontradas.

   En una terminal interactiva de Linux, ejecuta `./otz --check --fix-case` para revisar los cambios de mayúsculas y minúsculas en los nombres de archivo. El comando pide confirmación antes de renombrar cada archivo y vuelve a ejecutar la comprobación al terminar.
   Solo corrige el nombre del archivo. Comprueba primero los nombres de las carpetas y apunta `dataDirectory` a una ruta sin enlaces simbólicos en ningún tramo, incluidos los anteriores al datapack.

4. Inicia la copia con `./otz --config config.lua`. OTZ hace las comprobaciones básicas automáticamente y el inicio normal puede aplicar migraciones a la base. Mantén la base y las credenciales de pruebas separadas de las de producción. Prueba el login y crea un personaje. Guarda, detén y vuelve a iniciar el servidor para comprobar que conserva el inventario, el depot, las casas y las guilds. Si tienes un sitio de cuentas, prueba el registro, el login, el cambio de contraseña y las funciones de tienda y casas que uses.

`--check` comprueba la sintaxis de las bibliotecas Lua de `data/lib/` y de los scripts registrados en XML sin ejecutarlos. Si encuentra un error de sintaxis, el informe indica el archivo y la línea. El comando consulta la base de datos en modo de solo lectura y mantiene cerrados los puertos del servidor. El comando ejecuta `config.lua`, así que usa un archivo de configuración de confianza. Devuelve `0` si no hay errores, aunque haya avisos, y `1` si detecta errores o no puede escribir el informe.

Para el cambio definitivo, detén el servidor y pausa de nuevo los cambios desde la web. Haz una copia de seguridad nueva, restáurala en el servidor de destino y revísala antes de dar acceso a los jugadores. Para volver atrás, detén OTZ, restaura la base y la configuración anteriores e inicia el servidor viejo con el ejecutable que guardaste. Decide de antemano qué harás con el progreso de los jugadores tras el cambio.

## Ajustes de la base de datos

- **SQLite.** Define `sqlType = "sqlite"` y apunta `sqlFile` a la base copiada. El servicio necesita escritura en el archivo y en su carpeta, incluido el journal. Crea una base nueva con `./otz --init-sqlite` solo cuando empiezas desde cero.
- **MySQL o MariaDB.** Define `sqlType = "mysql"` y completa `sqlHost`, `sqlPort`, `sqlDatabase`, `sqlUser` y `sqlPass`. Mantén activo el modo SQL estricto. Los schemas originales de TFS están en [Fir3element/3777](https://github.com/Fir3element/3777/tree/29eb7a67e6994950687967f5afb69c39b04dd622/schemas).

En Linux, `sqlHost = "localhost"` (o vacío) usa el socket de `MYSQL_UNIX_PORT`, si está definido, o el que exista entre `/run/mysqld/mysqld.sock`, `/var/run/mysqld/mysqld.sock` y `/tmp/mysql.sock`, en ese orden. Para TCP, indica `sqlHost = "127.0.0.1"` o la dirección de la base. En Windows, `localhost` y el valor vacío usan TCP en `127.0.0.1`. En Docker, usa el nombre del servicio de la base. En TCP, el puerto sale de `sqlPort`, de `MYSQL_TCP_PORT` (cuando `sqlPort` es `0`) o del valor por defecto `3306`.

Mantén el modo estricto al validar. `--check` muestra `@@SESSION.sql_mode` en orden alfabético y avisa si `max_allowed_packet` es menor que 16.776.192 bytes con el almacenamiento de casas activo.

El almacenamiento de criaturas y el global de Lua admiten claves de hasta 32 caracteres UTF-8. El texto `"1"` identifica la misma clave que el número `1`. `"01"` y `"-1"` son claves de texto distintas. Las columnas enteras existentes conservan las claves numéricas y usan tablas auxiliares para el texto. Las columnas de texto guardan ambos tipos en la misma columna, con sus propios límites de longitud, juego de caracteres y cotejamiento. Si al guardar cambian los bytes de la clave o esta coincide con otra, la operación falla.

Al arrancar, OTZ prepara y comprueba por separado el almacenamiento de los personajes y el del mundo. Si la cuenta carece de permiso para crear una tabla auxiliar necesaria y se confirma que la tabla no existe, OTZ avisa y solo permite guardar claves numéricas en ese almacenamiento. Los errores inesperados de esquema o de acceso detienen el arranque. Conserva las tablas auxiliares si vuelves a una versión anterior de OTZ que solo gestiona claves numéricas. Los números de las columnas enteras siguen disponibles y la versión anterior no lee ni modifica las filas de texto de las tablas auxiliares.

Antes de editar directamente `otz_player_storage_text` u `otz_global_storage_text`, detén todas las instancias de OTZ que escriban en la base de datos. Tras el cambio, reinícialas antes de reanudar el servicio para que OTZ vuelva a detectar qué personajes y mundos tienen claves de texto.

Las claves de texto requieren InnoDB en la tabla base correspondiente, `player_storage` o `global_storage`. Con una tabla base MyISAM, las claves numéricas se siguen guardando, pero OTZ rechaza cualquier guardado que deba reconciliar claves de texto, incluso uno que solo tenga que eliminar filas de texto existentes. Las tablas auxiliares de texto deben seguir siendo InnoDB.

## Contraseñas

Mantén el modo de contraseña actual durante la prueba. El diagnóstico te avisa si un `encryptionType` desconocido pasa a `plain` o si el cambio de hash es incompatible. Al iniciar, OTZ puede convertir a hash las contraseñas en texto plano. Antes de reabrir el registro, comprueba que tu web use el mismo modo y el mismo formato de salt. Si cambias el tratamiento de contraseñas, prueba por separado el registro en la web, el restablecimiento de contraseña y el login con una cuenta antigua.

Para adoptar `bcrypt`, consulta [Operación](OPERATIONS.md#contraseñas).

## Funciones nativas y opcionales

Las funciones de TFS 0.3.7 y de OTX2 y los controles propios de OTZ quedan desactivados hasta que añadas la clave a `config.lua`, salvo funciones del TFS original como el modo espectador de Cast. Recorre la lista y activa solo lo que tu servidor necesita.

| Función | Claves | Estado |
|---|---|---|
| Cast (modo espectador) | `enableCast` | Activado por defecto. Extras opcionales: `castMaxViewers`, `castExpBonusPercent`, `castStableModeration`. |
| AutoLoot | `autoLootEnabled`, `autoLootMoneyIds`, `autoLootMaxItems`, `autoLootMaxItemsPremium`, `autoLootStorageKey` | Desactivado. |
| Daño abreviado y tope de absorción | `modifyDamageInK`, `useMaxAbsorbAll`, `maxAbsorbPercent` | Desactivado. |
| Monstruos que caminan sobre fields | `monsterWalkFields` | Desactivado. Actívalo solo si tu datapack espera ese comportamiento. |
| Monstruos cruzando fields (estilo OTX2) | `monstersCanWalkInFields` | Desactivado por defecto. Permite pisar un field en un paso que ignora su daño (si el monstruo permite ese tipo de field o huye tras un golpe); OTX2 usa `true`. |
| Retraso al mover ítems | `antiPushDelay` | Desactivado (`0`). Un valor positivo, en milisegundos, limita la frecuencia con la que cada jugador puede mover ítems entre casillas distintas o entre una ranura del inventario y la casilla que ocupa. |
| Formato de contraseña | `encryptionType`, `bcryptUpgradeOnLogin`, `bcryptLegacyType` | Por defecto del motor: `"sha1"` (`"plain"` en `config.lua.dist`; `"bcrypt"` en `deploy/config.production.lua`). Cámbialo solo cuando tu sitio web admita el formato. |
| Account Manager y protecciones | `accountManager`, `accountManagerMaxAccountsPerIP`, `accountManagerWindowSeconds`, `maxPacketsPerSecond`, `maxConnectionsPerIP`, `proxyProtocol` | Account Manager viene activado en `config.lua.dist` y `deploy/config.production.lua`. Los límites de registro y los controles de red se configuran por separado (consulta [Operación](OPERATIONS.md#perfil-de-producción)). |
| Tablas extra | Tablas que consultan tus scripts o tu sitio web | `--check` busca tablas ausentes en el SQL literal de las llamadas Lua `db` que reconoce. Puede pasar por alto nombres de tablas construidos en tiempo de ejecución. Añade las tablas necesarias desde el schema de tu datapack. |

En una base SQLite que ya existe, importa solo el SQL adicional de tu datapack, por ejemplo `sqlite3 yourdatabase.s3db < schemas/extra.sqlite.sql`. No vuelvas a aplicar `schemas/sqlite.sql` a una base con datos.

Consulta `config.lua.dist` y la [referencia completa de `config.lua` (318 claves)](https://otzengine.dev/es/docs/configuration/), y ejecuta `./otz --check --config config.lua` antes de reiniciar.

## Codificación de texto para clientes

`config.lua.dist` viene con `clientEncoding = "latin1"` para clientes oficiales 8.60 (convierte textos y nombres acentuados en UTF-8 a ISO-8859-1). Si un `config.lua` previo omite la clave, OTZ conserva `"raw"` para datapacks Latin-1 heredados o servidores con OTClient en UTF-8.
`WARN encoding` señala texto que puede mostrarse de forma incorrecta. Consulta [Codificación de texto](COMPATIBILITY.md#codificación-de-texto).

## Sitios web (AAC)

Los sitios web de cuentas (AAC, *automatic account creators*) gestionan cuentas y funciones relacionadas. Las pruebas de compatibilidad cubrieron flujos SQL seleccionados y el servidor 8.60 en MySQL y MariaDB con `STRICT_TRANS_TABLES`. Valida las páginas PHP, las sesiones HTTP y los formularios en tu entorno.

| AAC | Resultado y qué validar |
|---|---|
| MyAAC y Gesior Shop System | Registro, login, tienda, ranking por experiencia y baneo pasaron. La lectura de casas desde el AAC y la transferencia de propiedad por la subasta nativa del servidor pasaron en verificaciones separadas. Prueba las pujas desde el sitio web y las rutas de guerra de guild en tu entorno. |
| Gesior2012 para TFS 0.4 rev. 3703+ | Los schemas incluidos para MySQL y SQLite contienen `accounts.salt`. El inicio de sesión funcionó con SHA-1 del salt seguido de la contraseña. Para cuentas nuevas, comprueba que Gesior envíe un entero en `accounts.email_new_time`, una columna que añade su instalador. Una cadena vacía provocó el error `1366` en modo estricto. La página de personajes requiere la extensión `bcmath` de PHP para `bcdiv()`. Un personaje clonado con `players.save=0` recibió el objeto de la tienda en línea, pero el objeto solo se conservó después de habilitar el guardado en la copia. |
| Znote AAC, `TFS_03`, con salt desactivado | El registro, el inicio de sesión, la clasificación y los baneos funcionaron. La tienda entregó en la zona de protección, según el Lua del AAC. La lista de guerras consulta `guild_wars` con `guild_id`, `enemy_id`, `begin` y `end`. La lista de casas filtra por `houses.town`. Ajusta los identificadores de ciudad y las posiciones iniciales de Znote al mapa antes de crear personajes. |

Revisiones probadas: [Gesior2012](https://github.com/gesior/Gesior2012/tree/7178c39480d3de2199b1cfd3096612810b3bae30), [MyAAC](https://github.com/slawkens/myaac/tree/1ba781664b83a180eb1567a75f1bedfd396145ef), [Gesior Shop System](https://github.com/slawkens/myaac-plugins/tree/eea15e74e334cd3ad076410ef1ae7bf83fb4b985/gesior-shop-system) y [Znote AAC](https://github.com/Znote/ZnoteAAC/tree/dbc1e14ea7826942ebbc14b6671db860ccd059f2). Las notas detalladas de compatibilidad están en la [matriz de referencia técnica](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md) del repositorio en GitHub.

## Solución de problemas

Si algo falla durante la migración, empieza por estos casos:

| # | Síntoma | Causa | Solución |
|---|---|---|---|
| 1 | La conexión a la base falla, o llega al servidor equivocado, con `sqlHost = "localhost"` | En Linux, `localhost` selecciona un socket Unix, no TCP. En Windows usa TCP en `127.0.0.1`. Dentro de Docker es el propio contenedor. | Para TCP usa `sqlHost = "127.0.0.1"` y el `sqlPort` correcto. En Docker Compose usa el nombre del servicio de la base (`mariadb`). |
| 2 | Falla el registro o el inicio de sesión en el sitio web, o la base de datos indica que falta una columna (`1054 / 42S22`) | El schema o el algoritmo de contraseñas que espera el AAC puede diferir de la base de datos activa o de la configuración del servidor. Los schemas incluidos en OTZ contienen `accounts.salt`. | Comprueba la base de datos activa, en especial si importaste un schema antiguo. Compárala con el instalador del AAC en una **copia** y ajusta `encryptionType` al algoritmo del AAC. Consulta [Sitios web (AAC)](#sitios-web-aac). |
| 3 | `--check` informa un error en `mods directory` | OTZ busca una carpeta `mods/` en el directorio de trabajo. | Crea una carpeta `mods/` vacía o copia la tuya. |
| 4 | `--check` muestra `ERROR datapack data/items/items.otb`, o el arranque se detiene con `Unable to load items (OTB)!` | `data/items/items.otb` no existe, está en otra carpeta o viene de una revisión distinta de `items.xml`. | Copia `items.otb` y `items.xml` juntos desde tu datapack a `<dataDirectory>items/` y confirma `dataDirectory` en `config.lua`. |
| 5 | No se encuentra el mapa | OTZ abre `mapName` desde `world/` en el directorio de trabajo o desde `world/` dentro de `dataDirectory`. | Coloca el `.otbm` y sus archivos de casas y spawns en una de esas carpetas y confirma `mapName`. |
| 6 | Tras iniciar, los clientes de otras máquinas no se conectan o no entran al mundo | `TFS_FORCE_LOOPBACK=1` está definida. El servidor entonces escucha y anuncia solo `127.0.0.1`. La variable sirve para probar una copia de producción con seguridad en una sola máquina. | Quítala (`unset TFS_FORCE_LOOPBACK`, o en PowerShell `Remove-Item Env:TFS_FORCE_LOOPBACK`) para aceptar conexiones externas. Nunca la mantengas en producción. |
| 7 | Los clientes no alcanzan el servidor desde fuera o se quedan en la lista de personajes | Los puertos `7171` (login) o `7172` (juego) están bloqueados por el firewall del sistema, el de la nube o el router, o `ip` es incorrecta. | Permite TCP `7171` y `7172`, redirígelos en el router y define `ip` con la dirección pública. Nunca abras `3306`. |
| 8 | El servidor no arranca y muestra `proxyTrustedCIDRs: at least one prefix is required with proxyProtocol enabled`, o todos los jugadores parecen venir de una sola IP | `proxyProtocol = true` exige las direcciones del proxy. Detrás de un proxy y sin él, los límites por IP ven la dirección del proxy. | Activa `proxyProtocol` solo detrás de un proxy confiable que envíe PROXY protocol v1/v2 y lista sus direcciones en `proxyTrustedCIDRs`. Consulta [Operación](OPERATIONS.md#red-y-firewall). |

Si OTZ pone una casa en cuarentena o no carga sus objetos tras editar el mapa o `items.otb`, busca el ID de la casa y la causa en el registro de arranque. Restaura la casilla o la definición del objeto, o corrige los registros en una copia de la base de datos, y reinicia para comprobar que los objetos se cargan.

Para problemas con una descarga o con una prueba local, consulta [Instalación](INSTALL.md).
