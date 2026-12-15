# Compatibilidad

[English](../en/COMPATIBILITY.md) · **Español** · [Português](../pt-BR/COMPATIBILITY.md)

OTZ implementa el protocolo 8.60 y el modelo de servidor de TFS 0.4, tomando `r3777` como código de referencia para datapacks, `config.lua`, schemas SQL y la API Lua. Para consultar la cobertura línea por línea y las referencias al código original, abre la [matriz técnica de compatibilidad](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

OTZ implementa `1.499` de los `1.500` elementos registrados de `r3777`. Entre ellos hay `77` opcodes 8.60 de entrada y `139` de salida, `54` mensajes y comandos de Admin y Manager, `399` funciones de la API Lua del motor, `130` funciones de `data/lib`, `93` prefijos de constantes, `234` claves de `config.lua`, `234` registros XML y `31` tablas SQL. Solo falta el antiguo `ProtocolHTTP`, que ya venía desactivado en la compilación estándar de `r3777`. No hay elementos pendientes ni parciales.

## Datapacks de TFS 0.4

Las pruebas de extremo a extremo en 8.60 validaron los datapacks y mods originales de cuatro revisiones. Se comprobó la configuración, el arranque, el acceso, el movimiento, el chat, el combate, los hechizos, el diálogo con NPC, los comandos, el registro de muertes y la persistencia tras un reinicio limpio. Los archivos del datapack se usaron tal cual, salvo el ajuste de `r3749` descrito más abajo.

| Revisión | SQLite | MySQL 8 Strict / MariaDB 11 | Notas |
|---|---|---|---|
| `r3777` | Aprobado | MariaDB 11 aprobado | Revisión de referencia para API y comportamiento. |
| `r3884` | Aprobado | Ambos aprobados | OTZ lee `pickupable`, `text` y `date` de `items.xml` y aplica el texto y la fecha del tipo si el objeto no tiene valores propios. Si borras el texto de un objeto editable, seguirá vacío al guardar y volver a cargar. Las fechas del XML se expresan en segundos desde la época Unix, en un entero de 32 bits sin signo. Consulta las notas sobre Lua más abajo. |
| `r3973` | Aprobado | — | Datapack original validado en 8.60. |
| `r3749` | Aprobado, con nota del proyecto original | — | El `data/lib/000-constant.lua` original tiene una coma sobrante que impide cargar la biblioteca Lua hasta quitarla en una copia; el acceso, el combate, el registro de muertes y el guardado funcionan directamente. |

Ejecuta `./otz --check` para localizar errores de sintaxis Lua por archivo y línea antes de arrancar.

En `macos-latest`, la CI ejecuta las pruebas de paquetes y `build.sh`, con un trabajo separado para `internal/boot`. Los binarios distribuidos aún tienen pendiente la prueba de extremo a extremo en macOS.

### Lua en scripts personalizados de r3884

- `getPlayerSkillLevel(cid, skill)` devuelve por defecto el nivel base, como en `r3777`. Pasa `false` como tercer argumento para obtener el nivel efectivo. En `getCreatureMaxHealth`, `getCreatureMaxMana` y `getPlayerSoul`, pasa `true` como segundo argumento para obtener el valor base. Usa booleanos de Lua para estas opciones. Lua considera verdaderos tanto `0` como `"0"`.
- `getTownTemplePosition` siempre lee el ID de la ciudad del primer argumento. El almacenamiento de criaturas y el global de Lua admiten claves numéricas y de texto; consulta [Migración](MIGRATION.md#ajustes-de-la-base-de-datos).
- `dodirectory` carga archivos Lua a partir del directorio de datos configurado. Pasa `true` como segundo argumento para incluir los subdirectorios. El directorio de datos puede ser un enlace simbólico, pero dentro de él se rechazan los enlaces y las uniones de directorios de Windows.
- `--check` valida los scripts Lua que aparecen en archivos XML de `data/npc` con raíz `<npc>`. Cuando un jugador está cerrando sesión, el NPC mantiene su atención en él hasta recibir el evento de desaparición. En ventas a NPC, `doPlayerRemoveItem` respeta la opción del cliente de ignorar el equipo puesto si se omite `ignoreEquipped`.

## Correcciones heredadas de TFS 0.4

Conservando las reglas de juego esperadas de TFS 0.4, OTZ corrige fallos heredados del código de referencia en seguridad, persistencia, estabilidad y mecánicas. La siguiente tabla resume cada grupo por su efecto visible; el detalle elemento por elemento está en la [matriz técnica de compatibilidad](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

| Área | Qué fallaba en TFS 0.4 | Cómo lo resuelve OTZ |
|---|---|---|
| **Inyección de código Lua** | El texto escrito por jugadores en libros, informes de errores, opcodes extendidos, talkactions y scripts de NPC entraba directo como código Lua. | Trata la entrada del jugador como dato (texto), nunca como código ejecutable. |
| **Inyección SQL y escape** | Consultas concatenadas como texto, escape truncado en SQLite y comodines `LIKE` (`%`/`_`) sin escapar en búsquedas de cuentas, personajes y gremios. | Usa escrituras parametrizadas, escape seguro, rechazo de bytes inválidos y comparación literal de comodines en SQLite. |
| **Desbordamientos y paquetes malformados** | Búferes fijos en MOTD y guardados, lecturas más allá del fin del paquete (como en autowalk) y recursión sin límite en mapas OTBM y mochilas. | Valida el tamaño de cada paquete y los límites de lectura en mapas y contenedores, cerrando sesiones con paquetes truncados. |
| **Dupes en trade, casas, banco y correo** | Guardados separados permitían duplicar objetos u oro en intercambios, venta de casas, transferencias bancarias, correo offline y guerras; personajes con `save = 0` aún podían mover objetos. | Confirma todas las partes en una transacción atómica, evita desbordamientos de saldo, revierte ante fallos y bloquea transferencias de personajes congelados (`save = 0`). |
| **Rescate de objetos en casas al arrancar** | Los objetos móviles dentro de contenedores fijos retirados del mapa desaparecían en silencio al iniciar. | Mueve esos objetos a la casilla de la casa o al depot del dueño; si no hay destino válido o hay datos corruptos, pone la casa en cuarentena sin borrar filas de la base. |
| **Caídas en recargas** | Recargar vocaciones, `config.lua` con errores, mods o eventos podía tumbar el servidor o dejar referencias inválidas en scripts. | Aplica recargas con seguridad y mantiene intacta la configuración previa si el archivo nuevo tiene errores. |
| **Divisiones por cero y bucles infinitos** | Objetos con `worth <= 0`, intervalos en cero de NPC o invocaciones, `include` cíclicos en NPC, bucles de teletransporte y valores `NULL` en SQLite tumbaban el servidor. | Valida límites antes de dividir, corta ciclos de `include` y teletransporte, registra un bucle de teletransporte como máximo una vez por minuto, detiene a la misma criatura u objeto tras 64 teletransportes anidados y maneja columnas `NULL` de SQLite con seguridad. |
| **Baneos, listas de casa y camas** | Los baneos de personaje consultaban el ID temporal en vez del registro en la base; listas de casa y camas no revalidaban permisos al confirmar. | Revalida baneos de IP, cuenta, personaje (por registro persistido) y namelock antes de entrar al mundo, y comprueba propiedad/permisos al editar listas o usar camas. |
| **Privacidad de GM y monstruos invisibles** | Se podía atacar, seguir o seleccionar monstruos invisibles en la lista de batalla; invitaciones de party, trade y canales privados delataban GMs en *ghost mode*. | Exige comprobación real de visibilidad en combate, intercambios, party y canales para mantener ocultos a monstruos invisibles y GMs. |
| **Admin, Manager y límites por IP** | Sin clave RSA, Admin caía en silencio a texto plano; Admin/Manager aceptaban conexiones externas; los registros antiguos de IP nunca expiraban. | Rechaza sesiones Admin sin clave válida, restringe Admin y Manager al acceso local (`127.0.0.1`) y limpia registros inactivos de IP tras una hora. |
| **Integridad de la base de datos** | Los lotes de escritura en MySQL perdían la última fila; cambiar `encryptionType` convertía solo 1 cuenta; los errores al guardar casas se ignoraban; SQLite carecía de `guilds.balance` y tenía triggers rotos. | Escribe lotes completos, convierte todas las cuentas en una transacción, falla de forma segura ante errores SQL, soporta `guilds.balance` y corrige los triggers de SQLite. |
| **Combate, frags, skulls y loot** | La ventana diaria de frags duraba `84600 s` en vez de `86400 s`; con `useBlackSkull = false`, jugadores limpios podían recibir red skull; el loot perdía precisión; la línea de visión ignoraba el piso. | Usa días de `86400 s`, mantiene sin red skull a jugadores limpios, conserva la precisión del loot y valida visión entre pisos y maná en PvP. |
| **Inventario, tiendas, NPC y raids** | Quitar objetos fallaba con mochilas anidadas del mismo ID; fluidos, pilas pequeñas y cobros de NPC podían fallar; `refreshMap` omitía el primer objeto de la casilla; las raids dejaban referencias sueltas. | Cuenta el stock anidado de dentro hacia afuera, valida monedas y cobra pagos de NPC antes de entregar (con reembolso seguro), valida fluidos y pilas, refresca todos los objetos de la casilla y limpia referencias de raid. |
| **Comandos `/attr` y `/reload`** | En compilaciones GCC, `/attr destination x y z` guardaba `z, y, x`, `rates` y `execute` salían invertidos, `uid` aceptaba rangos inválidos y `balance` negativo desbordaba; `/reload mods` y `/reload all` fallaban. | Usa el orden natural en `/attr`, valida `uid` en `1000..65535`, limita `balance` negativo a `0` y admite `/reload mods` y `/reload all`. |
| **Logs y acentos en clientes 8.60** | Los logs de talkactions fallaban en silencio si faltaba `logs/talkactions/`; los textos en UTF-8 rompían acentos en clientes oficiales 8.60. | Crea `logs/talkactions/` automáticamente y convierte textos y nombres a Latin-1 con `clientEncoding = "latin1"` sin dañar bytes heredados. |

Por defecto, el movimiento de ítems conserva las reglas originales. El [intervalo opcional entre movimientos](OPERATIONS.md) solo afecta a los ítems que mueve un jugador en el suelo o entre una ranura y la casilla que ocupa. Sacar o meter ítems en un contenedor queda exento. Mover el propio contenedor entre casillas del suelo inicia el intervalo. También quedan exentos los movimientos en casas o durante intercambios activos y los que realizan el personal con permisos de movimiento, los NPC o los scripts.

## OTX2 y TFS 0.3.7

- **TFS 0.3.7:** las pruebas automatizadas cubren las [funciones opcionales](MIGRATION.md#funciones-nativas-y-opcionales) (como Cast y opciones de fields para monstruos); queda pendiente probar un datapack completo de 0.3.7.
- **OTX2 2.16:** hay claves opcionales disponibles, pero la compatibilidad completa con datapacks OTX2 aún no forma parte de los objetivos validados.

Los avisos del canal de Cast sobre entradas, salidas y cambios de nombre de espectadores usan el modo rojo (`0x0D`), compatible con clientes 8.60 como OTClientv8. Los avisos del marcador de guerras de gremios usan el mismo modo.

## Sitios web de cuentas

Consulta [Sitios web (AAC)](MIGRATION.md#sitios-web-aac) en la guía de migración para ver los flujos comprobados y notas de ajuste con MyAAC + Gesior Shop System, Gesior2012 y Znote AAC (`TFS_03`).

## Codificación de texto

Los clientes oficiales 8.60 utilizan ISO-8859-1 (Latin-1), que cubre los acentos de español, portugués, francés y alemán. Las compilaciones de OTClient en UTF-8 pueden mostrar polaco, ruso, chino, japonés y coreano.

- Usa `clientEncoding = "latin1"` (valor incluido en `config.lua.dist` para instalaciones nuevas) si atiendes clientes oficiales 8.60 con configuración, scripts o nombres con acentos en UTF-8. El UTF-8 válido se convierte a Latin-1, los bytes Latin-1 heredados se conservan y la puntuación tipográfica común (`—`, comillas curvas, puntos suspensivos) pasa a ASCII.
- Usa `clientEncoding = "raw"` (valor predeterminado del motor si la clave no existe en un `config.lua` previo) para conservar los bytes tal cual en datapacks Latin-1 heredados o servidores con OTClient en UTF-8. Los opcodes extendidos binarios, contraseñas, XML de estado y protocolos de administración mantienen siempre sus bytes originales.

Sigue [Preparar y validar una copia](MIGRATION.md#preparar-y-validar-una-copia) antes de cambiar la codificación en un servidor en producción.
