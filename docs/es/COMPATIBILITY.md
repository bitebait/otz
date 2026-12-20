# Compatibilidad

[English](../en/COMPATIBILITY.md) · **Español** · [Português](../pt-BR/COMPATIBILITY.md)

OTZ implementa el protocolo 8.60 y el modelo de servidor de TFS 0.4, tomando `r3777` como código de referencia para datapacks, `config.lua`, schemas SQL y la API Lua. Para la cobertura línea por línea, consulta la [matriz técnica de compatibilidad](https://github.com/bitebait/otz/blob/main/scripts/compat/MATRIX.md).

OTZ implementa `1.499` de los `1.500` elementos registrados de `r3777`. Entre ellos hay `77` opcodes 8.60 de entrada y `139` de salida, `54` mensajes y comandos de Admin y Manager, `399` funciones de la API Lua del motor, `130` funciones de `data/lib`, `93` prefijos de constantes, `234` claves de `config.lua`, `234` registros XML y `31` tablas SQL. Solo falta el antiguo `ProtocolHTTP`, que ya venía desactivado en la compilación estándar de `r3777`. No hay elementos pendientes ni parciales.

## Datapacks de TFS 0.4

Las pruebas de extremo a extremo en 8.60 validaron los datapacks y mods originales de cuatro revisiones. Se comprobó la configuración, el arranque, el acceso, el movimiento, el chat, el combate, los hechizos, el diálogo con NPC, los comandos, el registro de muertes y la persistencia tras un reinicio limpio. Los archivos del datapack se usaron tal cual, salvo el ajuste de `r3749` descrito más abajo.

| Revisión | SQLite | MySQL (estricto) / MariaDB | Notas |
|---|---|---|---|
| `r3777` | Aprobado | MariaDB aprobado | Revisión de referencia para API y comportamiento. |
| `r3884` | Aprobado | Ambos aprobados | OTZ lee `pickupable`, `text` y `date` de `items.xml` y aplica el texto y la fecha del tipo si el objeto no tiene valores propios. Si borras el texto de un objeto editable, seguirá vacío al guardar y volver a cargar. Las fechas del XML se expresan en segundos desde la época Unix, en un entero de 32 bits sin signo. Consulta las notas sobre Lua más abajo. |
| `r3973` | Aprobado | — | Datapack original validado en 8.60. |
| `r3749` | Aprobado, con nota del proyecto original | — | El `data/lib/000-constant.lua` original tiene una coma sobrante que impide cargar la biblioteca Lua hasta quitarla en una copia; el acceso, el combate, el registro de muertes y el guardado funcionan directamente. |

Ejecuta `./otz --check` para localizar errores de sintaxis Lua por archivo y línea antes de arrancar.

En macOS, la CI ejecuta las pruebas de paquetes y `build.sh`, con un trabajo separado para `internal/boot`. Los binarios distribuidos aún tienen pendiente la prueba de extremo a extremo en macOS.

### Lua en scripts personalizados de r3884

- `getPlayerSkillLevel(cid, skill)` devuelve por defecto el nivel base, como en `r3777`. Pasa `false` como tercer argumento para obtener el nivel efectivo. En `getCreatureMaxHealth`, `getCreatureMaxMana` y `getPlayerSoul`, pasa `true` como segundo argumento para obtener el valor base. Usa booleanos de Lua para estas opciones. Lua considera verdaderos tanto `0` como `"0"`.
- `getTownTemplePosition` siempre lee el ID de la ciudad del primer argumento. El almacenamiento de criaturas y el global de Lua admiten claves numéricas y de texto; consulta [Migración](MIGRATION.md#ajustes-de-la-base-de-datos).
- `dodirectory` carga archivos Lua a partir del directorio de datos configurado. Pasa `true` como segundo argumento para incluir los subdirectorios. El directorio de datos puede ser un enlace simbólico, pero dentro de él se rechazan los enlaces y las uniones de directorios de Windows.
- `--check` valida los scripts Lua que aparecen en archivos XML de `data/npc` con raíz `<npc>`. Cuando un jugador está cerrando sesión, el NPC mantiene su atención en él hasta recibir el evento de desaparición. En ventas a NPC, `doPlayerRemoveItem` respeta la opción del cliente de ignorar el equipo puesto si se omite `ignoreEquipped`.

## Estabilidad y protecciones integradas

OTZ mantiene fiel la jugabilidad 8.60 con foco en seguridad, persistencia atómica y estabilidad en ejecución.

| Área | Cómo lo gestiona OTZ |
|---|---|
| Aislamiento de entrada Lua | Trata la entrada del jugador en libros, reportes, opcodes, talkactions y NPCs solo como texto, nunca como código. |
| Consultas SQL y escape | Usa escrituras parametrizadas y escape seguro, incluido SQLite y comodines LIKE. |
| Validación de paquetes y mapas | Aplica controles estrictos de longitud, cálculos y profundidad de contenedores, cerrando sesiones malformadas. |
| Guardados económicos atómicos | Graba comercios, casas, banco, correo y guerras de gremio en una única transacción SQL con reversión ante error, sin duplicar objetos ni oro. |
| Integridad de la base de datos | Escribe lotes completos en MySQL, convierte `encryptionType` de todas las cuentas en una sola transacción y se detiene con seguridad ante errores SQL. |
| Tiendas y pagos a NPC | Valida las monedas y cobra el pago del NPC antes de entregar, con reembolso seguro. |
| Resguardo de objetos en casas | Rescata objetos movibles de contenedores fijos retirados al piso de la casa o al Depot, o aísla la casa con seguridad. |
| Recargas y bucles seguros | Conserva la configuración previa si falla una recarga y corta bucles de teletransporte o NPC con seguridad. |
| Baneos y visibilidad | Revalida baneos guardados en la base de datos y aplica controles de visibilidad para criaturas invisibles y Ghost Mode. |
| Admin y límites por IP | Restringe Admin y Manager a `127.0.0.1` por defecto y acota las tablas de seguimiento por IP. |
| Combate, frags y visión | Aplica días de frag de 86400 s, reglas consistentes de skull y control de visión por piso. |
| Comandos, logs y codificación | Valida `/attr` y `/reload mods`, crea `logs/talkactions/` automáticamente y convierte acentos Latin-1 con seguridad. |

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
