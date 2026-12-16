# Referencia de config.lua

[English](../en/CONFIG.md) · **Español** · [Português](../pt-BR/CONFIG.md)

El `config.lua` define red, base, rates, combate y funciones opcionales de OTZ. Abajo están las **318 claves canónicas** y los **20 aliases heredados**, con el valor por defecto y el efecto.

Usa `Ctrl+F` para encontrar cualquier clave al momento.

## Cómo configurar sin equivocarte

1. **Primer uso automático.** Sin `--config`, si no existe `config.lua`, OTZ copia `config.lua.dist`. Con SQLite y `sqlFile = "theforgottenserver.s3db"`, crea el archivo inicial de la base a partir de `schemas/sqlite.sql`.
2. **Valida antes de abrir (`--check`).** Ejecuta `./otz --check` (`.\otz.exe --check` en Windows) para revisar sintaxis, nombres de claves, aliases y límites en modo solo lectura, sin abrir puertos.
3. **Reinicio (`*`) o recarga en vivo (`/reload config`).** El asterisco `*` en la columna **Clave** marca las `73` claves que solo valen después de reiniciar el servidor. Las otras `245` entran al momento: dentro del juego, ejecuta `/reload config`. Quien está online sigue conectado.
4. **Formato de `true` y `false`.** Las claves nuevas marcadas como `booleano Lua` en las secciones 10, 11 y 12 exigen `true` o `false` sin comillas (prefiere `true`/`false` en el archivo entero).
5. **Antes de abrir el servidor,** revisa `ip`, `sqlType`, `sqlHost`, `sqlUser`, `sqlPass`, `encryptionType`, `accountManager`, `clientEncoding`, `maxConnectionsPerIP` y `maxPacketsPerSecond`.
6. **Variables extra de tu datapack.** Cualquier variable global extra en `config.lua` sigue disponible en tus scripts Lua con `getConfigValue("nombreDeLaClave")`.

## Ejemplos listos por escenario

### Prueba local rápida (SQLite)

```lua
-- Solo esta máquina. Para abrir al público, cambia a tu IP o dominio.
ip = "127.0.0.1"
sqlType = "sqlite"
-- Archivo que OTZ crea desde schemas/sqlite.sql en el primer uso.
sqlFile = "theforgottenserver.s3db"
encryptionType = "plain"
accountManager = true
-- Rate de experiencia de esta prueba. Ajústala a tu servidor.
rateExperience = 5.0
-- Acentos en el cliente 8.60.
clientEncoding = "latin1"
```

### Servidor abierto con MySQL o MariaDB y límites de red

```lua
-- IP pública o dominio que el cliente usa para entrar.
ip = "203.0.113.10"
sqlType = "mysql"
sqlHost = "127.0.0.1"
-- Cambia el nombre de la base, el usuario y la contraseña.
sqlDatabase = "otz"
sqlUser = "otz_server"
sqlPass = "cambia-esta-contrasena"
-- Servidor nuevo: contraseñas con bcrypt.
encryptionType = "bcrypt"
maxPacketsPerSecond = 40
maxConnectionsPerIP = 10
maxConnections = 512
```

### Funciones opcionales de OTZ (AutoLoot, Cast System y `/metrics`)

```lua
autoLootEnabled = true
-- IDs de las monedas de tu datapack (gold, platinum, crystal). Cámbialos si los tuyos son distintos.
autoLootMoneyIds = "2148,2152,2160"
autoLootMaxItems = 10
autoLootMaxItemsPremium = 20
enableCast = true
castMaxViewers = 50
castExpBonusPercent = 5
-- Déjalo en 127.0.0.1 para que las métricas no queden abiertas en internet.
metricsListen = "127.0.0.1:9090"
slowScriptThresholdMs = 50
slowTickThresholdMs = 50
```

## Opciones de CLI y variables de entorno

### Opciones de CLI que sobrescriben `config.lua`

Las opciones con valor aceptan `--flag VALOR` o `--flag=VALOR`. Si el valor contiene `=`, sepáralo con un espacio (`--config a=b.lua`).

| Opción | Qué sobrescribe al iniciar |
|---|---|
| `--config ARCHIVO` | Carga otro archivo de configuración en lugar de `config.lua`. |
| `--data-directory CARPETA` | Sobrescribe `dataDirectory` con otra carpeta de datapack. |
| `--ip DIRECCIÓN` | Sobrescribe `ip` anunciada a los clientes. |
| `--login-port PUERTO` | Sobrescribe `loginPort`. |
| `--game-port PUERTO` | Sobrescribe `gamePort`. |
| `--admin-port PUERTO` | Sobrescribe `adminPort`. |
| `--manager-port PUERTO` | Sobrescribe `managerPort`. |
| `--status-port PUERTO` | Sobrescribe `statusPort`. |
| `--runfile ARCHIVO` | Sobrescribe `runFile`. `0`, `false` o `no` lo desactivan (`--runfile=0`); vacío mantiene `config.lua`. |
| `--log ARCHIVO` | Sobrescribe `outputLog` (`0`, `false` o `no` lo desactivan; vacío mantiene `config.lua`). |
| `--closed` | Inicia el servidor con el acceso de jugadores cerrado. |
| `--no-script` | Omite la carga de los sistemas principales de scripts Lua. |

### Opciones de modo y operación

Estas opciones eligen cómo arranca OTZ. No sustituyen una clave de `config.lua`.

| Opción | Qué hace |
|---|---|
| `-h`, `--help` | Muestra esta ayuda. |
| `-v`, `--version` | Muestra versión, build, plataforma y la línea de compatibilidad. |
| `--check` | Revisión de solo lectura de config, rutas, base, Lua y datapack. No abre puertos. |
| `--check --fix-case` | En una terminal Linux, muestra cada cambio de mayúsculas y pide confirmación antes de aplicarlo. |
| `--init-sqlite [ARCHIVO]` | Crea una base SQLite desde `schemas/sqlite.sql` (por defecto `sqlFile` o `theforgottenserver.s3db`). |
| `--no-color` | Desactiva los colores ANSI. |
| `--admission-control-socket=RUTA` | Solo Linux. Atiende el control de admisión en este socket Unix absoluto. Apagado por defecto. |

### Variables de entorno útiles

| Variable | Para qué sirve |
|---|---|
| `GOGC`, `GOMEMLIMIT` | Ajustan la frecuencia de pausas de memoria (GC) y el límite de RAM del runtime Go. Sin definirlas, OTZ reduce `GOGC` una sola vez tras el arranque únicamente si el heap activo supera `768 MiB`, manteniendo un piso de `60`. |
| `NO_COLOR`, `CI`, `TERM=dumb` | Desactivan los colores ANSI en la terminal (`NO_COLOR` o `CI` no vacíos, o `TERM=dumb`). |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | Seleccionan el idioma de salida de `otz --check` (en este orden: EN, ES o PT-BR; por defecto EN). |
| `TFS_FORCE_LOOPBACK=1` | Ata los listeners al loopback en una prueba local, aunque `ip` anuncie otra dirección. |

## Referencia completa de las 318 claves

**Cómo leer las tablas.** **Clave** es el nombre en `config.lua` (`*` significa reinicio, como en el paso 3 de arriba). **Por defecto** es el valor del motor cuando omites la línea (`config.lua.dist` ya trae ejemplos como `rateExperience = 5.0`). **Para qué sirve** dice el efecto.

### 1. Red, puertos e identificación del servidor

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `worldId`* | `0` | Identificador numérico del mundo (útil en configuraciones multi-mundo). |
| `ip`* | `"127.0.0.1"` | Dirección IP o dominio anunciado a los clientes al conectar. |
| `bindOnlyGlobalAddress`* | `true` | Si es `true`, escucha solo en la dirección definida en `ip`; `false` escucha en todas las interfaces. |
| `loginPort`* | `7171` | Puerto TCP del servidor de login (lista de personajes). |
| `gamePort`* | `7172` | Puerto TCP del servidor de juego. |
| `statusPort`* | `7171` | Puerto TCP usado para consultas de estado del servidor. |
| `adminPort`* | `7171` | Puerto TCP del protocolo OTAdmin (restringido a loopback en OTZ). |
| `managerPort`* | `7171` | Puerto TCP del protocolo Manager (restringido a loopback en OTZ). |
| `serverName` | `""` | Nombre público del servidor mostrado en el estado y mensajes. |
| `ownerName` | `""` | Nombre del administrador mostrado en las consultas de estado. |
| `ownerEmail` | `""` | Correo de contacto informado en las consultas de estado. |
| `url` | `""` | Dirección del sitio web oficial informada en las consultas de estado. |
| `location` | `""` | Región o país del servidor informado en las consultas de estado. |
| `motd` | `""` | Mensaje del día mostrado al jugador en la pantalla de login. |
| `maxPlayers` | `1000` | Límite máximo de jugadores conectados al mismo tiempo. |
| `loginTries` | `3` | Intentos de login fallidos antes de aplicar bloqueo temporal por IP (`0` desactiva). |
| `retryTimeout` | `30000` | Tiempo de espera (ms) antes de reintentar el login tras un fallo. |
| `loginTimeout` | `5000` | Duración (ms) del bloqueo temporal de IP tras superar `loginTries`. |
| `statusTimeout` | `5000` | Intervalo mínimo (ms) entre respuestas de estado para la misma IP. |
| `replaceKickOnLogin` | `true` | Desconecta la sesión anterior cuando el mismo personaje vuelve a iniciar sesión. |
| `forceSlowConnectionsToDisconnect` | `false` | Desconecta clientes cuya conexión no logra seguir el ritmo de envío de paquetes. |
| `loginOnlyWithLoginServer`* | `false` | Exige pasar por un servidor de login dedicado antes de conectar al juego. |
| `premiumPlayerSkipWaitList` | `false` | Permite que las cuentas premium salten la cola de espera cuando el servidor está lleno. |
| `autoBanishUnknownBytes` | `false` | Banea automáticamente la IP al recibir encabezados de protocolo desconocidos. |
| `managerPassword` | `""` | Contraseña del protocolo Manager (déjala vacía para mantenerlo desactivado). |
| `managerLocalhostOnly` | `true` | Mantiene el protocolo Manager restringido a `127.0.0.1` (`false` se ignora en OTZ; usa túnel SSH o VPN). |
| `managerConnectionsLimit` | `1` | Número máximo de conexiones simultáneas al protocolo Manager. |
| `managerLogs` | `false` | Registra los eventos y comandos recibidos por el protocolo Manager. |
| `adminPassword` | `""` | Contraseña del protocolo OTAdmin (déjala vacía para mantenerlo desactivado). |
| `adminLocalhostOnly` | `true` | Mantiene OTAdmin restringido a `127.0.0.1` (`false` se ignora en OTZ; usa túnel SSH o VPN). |
| `adminConnectionsLimit` | `1` | Número máximo de conexiones simultáneas al protocolo OTAdmin. |
| `adminRequireLogin` | `true` | Exige autenticación con contraseña antes de aceptar comandos por OTAdmin. |
| `adminEncryption` | `""` | Modo de cifrado para el protocolo OTAdmin (vacío o `rsa1024xtea`). |
| `adminEncryptionData` | `""` | Ruta o datos de la clave usada cuando `adminEncryption` está activo. |
| `adminLogs` | `false` | Registra sesiones y comandos ejecutados mediante el protocolo OTAdmin. |
| `defaultPriority`* | `"high"` | Aceptada por compatibilidad con `config.lua` de TFS 0.4; sin efecto en el motor OTZ. |
| `niceLevel` | `5` | Aceptada por compatibilidad con `config.lua` de TFS 0.4; ajusta la prioridad desde el sistema operativo. |
| `coresUsed` | `"-1"` | Aceptada por compatibilidad con `config.lua` de TFS 0.4; OTZ delega los núcleos al runtime Go. |
| `promptExceptionTracerErrorBox` | `true` | Aceptada por compatibilidad con `config.lua` de TFS 0.4; sin efecto en OTZ. |

### 2. Base de datos, contraseñas (`encryptionType`/`bcrypt`) y RSA

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `sqlType`* | `"sqlite"` | Motor de base de datos: `sqlite` o `mysql` (cubre MySQL y MariaDB). |
| `sqlHost`* | `"localhost"` | Dirección del servidor MySQL o MariaDB. |
| `sqlPort`* | `3306` | Puerto TCP del servidor MySQL o MariaDB. |
| `sqlDatabase`* | `"theforgottenserver"` | Nombre de la base de datos usada con `sqlType = "mysql"`. |
| `sqlUser`* | `"root"` | Usuario de acceso a MySQL o MariaDB. |
| `sqlPass`* | `""` | Contraseña del usuario definido en `sqlUser`. |
| `sqlFile`* | `"forgottenserver.s3db"` | Ruta del archivo SQLite usado cuando `sqlType = "sqlite"`. |
| `sqlKeepAlive`* | `0` | Intervalo (s) para mantener viva la conexión SQL (`0` desactiva). |
| `mysqlReadTimeout`* | `10` | Tiempo límite (s) para lecturas en MySQL/MariaDB (`0` desactiva). |
| `mysqlWriteTimeout`* | `10` | Tiempo límite (s) para escrituras en MySQL/MariaDB (`0` desactiva). |
| `startupDatabaseOptimization`* | `true` | Ejecuta la optimización de tablas SQL al iniciar el servidor. |
| `encryptionType`* | `"sha1"` | Formato de contraseña de cuentas: `plain`, `md5`, `sha1`, `sha256`, `sha512` o `bcrypt`. |
| `bcryptLegacyType`* | `""` | Algoritmo antiguo (`plain`, `md5`, `sha1`, `sha256`, `sha512`) para validar contraseñas previas al migrar a `bcrypt` sin marcador en la base. |
| `bcryptUpgradeOnLogin` | `false` | Convierte automáticamente hashes antiguos a `bcrypt` tras un login válido cuando `encryptionType = "bcrypt"`. |
| `generateAccountSalt` | `false` | Genera un salt aleatorio por cuenta al crear o actualizar contraseñas en esquemas con la columna `accounts.salt`. |
| `rsaModulus`* | `""` | Módulo RSA personalizado (decimal) para reemplazar la clave por defecto del protocolo 8.60. |
| `rsaPrime1`* | `""` | Primer primo RSA `p` (decimal) para una clave personalizada. |
| `rsaPrime2`* | `""` | Segundo primo RSA `q` (decimal) para una clave personalizada. |
| `rsaPrivate`* | `""` | Exponente privado RSA `d` (decimal) para una clave personalizada. |
| `rsaPublic`* | `""` | Exponente público RSA `e` (decimal) para una clave personalizada. |

### 3. Mapa, directorios, guardados y limpieza

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `dataDirectory`* | `"data/"` | Carpeta raíz del datapack con mapa, scripts, monstruos, NPCs y XMLs. |
| `logsDirectory`* | `"logs/"` | Carpeta donde el servidor guarda logs de salida, canales, admin y manager. |
| `mapName`* | `"forgotten.otbm"` | Nombre del archivo `.otbm` cargado desde `data/world/`. |
| `mapAuthor` | `"Unknown"` | Autor del mapa informado en las consultas de estado. |
| `randomizeTiles`* | `true` | Aplica variación visual a los suelos compatibles al cargar el mapa. |
| `storeTrash`* | `true` | Indexa objetos descartados en el mapa para acelerar limpiezas a cambio de un poco más de RAM. |
| `cleanProtectedZones` | `true` | Incluye las casillas de Protection Zone en la limpieza del mapa. |
| `mailboxDisabledTowns` | `""` | Lista separada por comas de IDs de ciudades donde los buzones quedan desactivados. |
| `tileLimit` | `0` | Límite de objetos apilados en casillas normales (`0` desactiva). |
| `protectionTileLimit` | `0` | Límite de objetos apilados en casillas de Protection Zone (`0` desactiva). |
| `houseTileLimit` | `0` | Límite de objetos apilados en casillas de casas (`0` desactiva). |
| `globalSaveEnabled`* | `true` | Activa la programación diaria del Server Save global. |
| `globalSaveHour`* | `8` | Hora (`0`–`23`) a la que se ejecuta el Server Save global. |
| `globalSaveMinute`* | `0` | Minuto (`0`–`59`) en que se ejecuta el Server Save global. |
| `shutdownAtGlobalSave` | `false` | Detiene el proceso del servidor tras completar el Server Save global. |
| `cleanMapAtGlobalSave` | `true` | Limpia objetos sueltos del mapa durante el Server Save global. |
| `saveGlobalStorage` | `true` | Guarda los valores de global storage en la base de datos durante el guardado. |
| `savePlayerData` | `true` | Guarda el estado de los jugadores en la base al desconectar o guardar (`false` solo para pruebas). |
| `storePlayerDirection` | `false` | Guarda y restaura la dirección hacia la que miraba el personaje al desconectar. |
| `confirmOutdatedVersion` | `true` | Exige confirmación al cargar archivos de mapa o ítems con versión desactualizada. |
| `skipItemsVersionCheck` | `true` | Omite la comprobación estricta de versión de `items.otb` al iniciar. |
| `maximumDoorLevel` | `500` | Nivel máximo aceptado por puertas de nivel en el mapa. |

### 4. Rates, experiencia, stamina y progresión

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `experienceStages`* | `false` | Activa los tramos de experiencia por nivel definidos en `data/XML/stages.xml`. |
| `rateExperience` | `1` | Multiplicador base de experiencia obtenida al derrotar criaturas. |
| `rateExperienceFromPlayers` | `0` | Multiplicador de experiencia obtenida al matar jugadores (`0` desactiva). |
| `rateSkill` | `1` | Multiplicador de avance de skills de combate y pesca. |
| `rateMagic` | `1` | Multiplicador de avance de Magic Level al gastar maná. |
| `rateLoot` | `1` | Multiplicador de probabilidad de drop de loot en criaturas. |
| `rateSpawn` | `1` | Multiplicador de la velocidad de respawn de monstruos en el mapa. |
| `rateSpawnMin` | `= rateSpawn` | Límite mínimo de la tasa de respawn (`r3749`–`r3973`; también actúa como respaldo si se omite `rateSpawn`). |
| `rateSpawnMax` | `= rateSpawn` | Límite máximo de la tasa de respawn (`r3749`–`r3973`; también actúa como respaldo si se omite `rateSpawn`). |
| `minLevelThresholdForKilledPlayer` | `0.9` | Proporción mínima de nivel de la víctima frente al atacante para dar experiencia PvP (`0` quita el mínimo). |
| `maxLevelThresholdForKilledPlayer` | `1.1` | Proporción máxima de nivel de la víctima frente al atacante para dar experiencia PvP (`0` quita el tope). |
| `rateStaminaLoss` | `1` | Multiplicador del consumo de stamina durante el combate. |
| `rateStaminaGain` | `3` | Minutos desconectado necesarios para recuperar 1 minuto de stamina en el rango normal. |
| `rateStaminaThresholdGain` | `12` | Minutos desconectado necesarios para recuperar 1 minuto de stamina en el rango de bonificación. |
| `staminaRatingLimitTop` | `2460` | Umbral de stamina (min) por encima del cual se aplica `rateStaminaAboveNormal` (por defecto `2460` = 41 h). |
| `staminaRatingLimitBottom` | `840` | Umbral de stamina (min) por debajo del cual se aplica `rateStaminaUnderNormal` (por defecto `840` = 14 h). |
| `staminaLootLimit` | `840` | Stamina mínima (min) necesaria para recibir loot de monstruos (por defecto `840` = 14 h). |
| `rateStaminaAboveNormal` | `1.5` | Multiplicador de experiencia aplicado durante la stamina de bonificación. |
| `rateStaminaUnderNormal` | `0.5` | Multiplicador de experiencia aplicado cuando la stamina cae por debajo de `staminaRatingLimitBottom`. |
| `staminaThresholdOnlyPremium` | `true` | Restringe la bonificación de experiencia por stamina alta solo a cuentas premium. |
| `gainExperienceColor` | `215` | Código de color del texto animado de ganancia de experiencia en el cliente 8.60. |
| `displaySkillLevelOnAdvance` | `false` | Muestra el nivel alcanzado en los mensajes de avance de skill. |
| `freePremium` | `false` | Otorga beneficios de cuenta premium a todos los jugadores. |
| `premiumForPromotion` | `true` | Exige cuenta premium para mantener activa la promoción de vocación. |
| `updatePremiumStateAtStartup` | `true` | Actualiza los días y el estado premium en la base de datos al iniciar. |
| `highscoreDisplayPlayers` | `10` | Cantidad de jugadores mostrados en cada lista de highscores dentro del juego. |
| `updateHighscoresAfterMinutes` | `60` | Intervalo (min) entre actualizaciones automáticas de la caché de highscores (`0` desactiva). |
| `bankSystem` | `true` | Activa el saldo bancario del personaje para casas, gremios y NPCs. |

### 5. Combate, PvP, skulls, frags y penalización por muerte

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `worldType` | `"open"` | Regla de PvP del mundo: `open`, `optional` o `hardcore`. |
| `protectionLevel` | `1` | Nivel mínimo de personaje para participar en combate PvP. |
| `pvpTileIgnoreLevelAndVocationProtection` | `true` | Permite el combate en casillas PvP (arenas) ignorando `protectionLevel` y la protección de vocación. |
| `pzLocked` | `60000` | Tiempo (ms) durante el cual el atacante no puede entrar en Protection Zone ni desconectar tras atacar. |
| `huntingDuration` | `60000` | Duración (ms) del estado de combate tras infligir o recibir daño. |
| `loginProtectionPeriod` | `10000` | Tiempo (ms) de bloqueo de ataque tras iniciar sesión (protección contra magebomb). |
| `stairhopDelay` | `2000` | Retraso (ms) antes de atacar tras cambiar de piso por escaleras, rampas o agujeros. |
| `pushCreatureDelay` | `2000` | Intervalo mínimo (ms) entre empujones de criaturas por un jugador. |
| `fieldOwnershipDuration` | `5000` | Tiempo (ms) durante el cual un jugador sigue siendo responsable del daño de un campo mágico que creó. |
| `stopAttackingAtExit` | `false` | Detiene el ataque automático cuando el cliente cierra la conexión de forma abrupta. |
| `noDamageToSameLookfeet` | `false` | Impide el daño PvP entre jugadores con el mismo color de botas (`lookFeet`, habitual en servidores war). |
| `allowFightback` | `true` | Permite que el jugador atacado contraataque sin recibir PZ lock de agresor. |
| `optionalWarAttackableAlly` | `false` | Permite atacar aliados durante guerras de gremios en mundos `optional` PvP. |
| `fistBaseAttack` | `7` | Valor base de ataque sin armas (Fist Fighting). |
| `criticalHitChance` | `1` | Probabilidad porcentual (`0`–`100`) de asestar un golpe crítico físico. |
| `criticalHitMultiplier` | `1` | Multiplicador aplicado al daño cuando ocurre un golpe crítico. |
| `displayCriticalHitNotify` | `false` | Muestra un aviso animado en el mapa cuando ocurre un golpe crítico. |
| `removeWeaponAmmunition` | `true` | Consume munición (flechas, virotes, estrellas) al atacar a distancia. |
| `removeWeaponCharges` | `true` | Consume cargas de armas con usos limitados al atacar. |
| `removeRuneCharges` | `true` | Consume cargas de runas al usarlas. |
| `showHealingDamage` | `false` | Muestra el valor animado de curación de vida en jugadores. |
| `showHealingDamageForMonsters` | `false` | Muestra el valor animado de curación de vida en monstruos. |
| `healthHealingColor` | `18` | Código de color del texto animado de curación de vida. |
| `manaHealingColor` | `112` | Código de color del texto animado de recuperación de maná. |
| `showManaChange` | `false` | Muestra el valor animado de ganancia o pérdida de maná en jugadores. |
| `showManaChangeForMonsters` | `false` | Muestra el valor animado de cambio de maná en monstruos. |
| `addManaSpentInPvPZone` | `true` | Cuenta el maná gastado dentro de zonas PvP para el avance de Magic Level. |
| `squareColor` | `0` | Código de color del recuadro mostrado alrededor del atacante en combate. |
| `whiteSkullTime` | `900000` | Duración (ms) de la White Skull tras atacar sin justificación a otro jugador. |
| `useFragHandler` | `true` | Activa el conteo de muertes injustificadas (frags) para Red Skull, Black Skull y baneos. |
| `useBlackSkull` | `false` | Activa el sistema de Black Skull; si es `false`, superar los frags aplica baneo automático. |
| `redSkullLength` | `2592000` | Duración (s) de la Red Skull (por defecto `2592000` = 30 días). |
| `blackSkullLength` | `3888000` | Duración (s) de la Black Skull (por defecto `3888000` = 45 días). |
| `dailyFragsToRedSkull` | `3` | Muertes injustificadas en la primera ventana (`fragsFirstLimit`) para recibir Red Skull. |
| `weeklyFragsToRedSkull` | `5` | Muertes injustificadas en la segunda ventana (`fragsSecondLimit`) para recibir Red Skull. |
| `monthlyFragsToRedSkull` | `10` | Muertes injustificadas en la tercera ventana (`fragsThirdLimit`) para recibir Red Skull. |
| `dailyFragsToBlackSkull` | `= dailyFragsToRedSkull` | Frags diarios adicionales sumados a `dailyFragsToRedSkull` para recibir Black Skull. |
| `weeklyFragsToBlackSkull` | `= weeklyFragsToRedSkull` | Frags semanales adicionales sumados a `weeklyFragsToRedSkull` para recibir Black Skull. |
| `monthlyFragsToBlackSkull` | `= monthlyFragsToRedSkull` | Frags mensuales adicionales sumados a `monthlyFragsToRedSkull` para recibir Black Skull. |
| `dailyFragsToBanishment` | `= dailyFragsToRedSkull` | Frags diarios adicionales sumados a `dailyFragsToRedSkull` para baneo automático con `useBlackSkull = false`. |
| `weeklyFragsToBanishment` | `= weeklyFragsToRedSkull` | Frags semanales adicionales sumados a `weeklyFragsToRedSkull` para baneo automático con `useBlackSkull = false`. |
| `monthlyFragsToBanishment` | `= monthlyFragsToRedSkull` | Frags mensuales adicionales sumados a `monthlyFragsToRedSkull` para baneo automático con `useBlackSkull = false`. |
| `fragsFirstLimit` | `86400` | Duración (s) de la primera ventana de conteo de frags (por defecto `86400` = 1 día). |
| `fragsSecondLimit` | `604800` | Duración (s) de la segunda ventana de conteo de frags (por defecto `604800` = 7 días). |
| `fragsThirdLimit` | `2592000` | Duración (s) de la tercera ventana de conteo de frags (por defecto `2592000` = 30 días). |
| `blackSkulledDeathHealth` | `40` | Puntos de vida con los que renace un jugador Black Skull al morir. |
| `blackSkulledDeathMana` | `0` | Puntos de maná con los que renace un jugador Black Skull al morir. |
| `deathContainerId` | `1987` | ID del contenedor (por defecto `1987`, bolsa) entregado al renacer sin mochila. |
| `deathListEnabled` | `true` | Registra el historial de muertes de jugadores en la base de datos. |
| `deathListRequiredTime` | `60000` | Ventana (ms) previa a la muerte en la que los atacantes quedan registrados. |
| `deathAssistCount` | `1` | Número máximo de asistencias adicionales registradas en una muerte PvP. |
| `blessings` | `true` | Activa el sistema de bendiciones para reducir las pérdidas al morir. |
| `blessingOnlyPremium` | `true` | Restringe los beneficios de las bendiciones solo a cuentas premium. |
| `blessingReductionBase` | `30` | Reducción porcentual base en la pérdida de objetos con la primera bendición. |
| `blessingReductionDecrement` | `5` | Reducción porcentual adicional aplicada por cada bendición extra en la pérdida de objetos. |
| `eachBlessReduction` | `8` | Reducción porcentual por bendición en la pérdida de experiencia, Magic Level y skills al morir. |
| `notationsToBan` | `3` | Cantidad de anotaciones de reglas que derivan en un baneo automático. |
| `warningsToFinalBan` | `4` | Cantidad de advertencias necesarias para aplicar un baneo final. |
| `warningsToDeletion` | `5` | Cantidad de advertencias que provocan la eliminación de la cuenta. |
| `banLength` | `604800` | Duración por defecto (s) de un baneo estándar (por defecto `604800` = 7 días). |
| `killsBanLength` | `604800` | Duración (s) del baneo por exceso de frags cuando `useBlackSkull = false`. |
| `finalBanLength` | `2592000` | Duración (s) del baneo final (por defecto `2592000` = 30 días). |
| `ipBanishmentLength` | `86400` | Duración (s) de un baneo de dirección IP (por defecto `86400` = 24 h). |
| `broadcastBanishments` | `true` | Anuncia los baneos en un mensaje global para todos los jugadores conectados. |
| `maxViolationCommentSize` | `60` | Longitud máxima en caracteres del comentario de una sanción o infracción. |
| `violationNameReportActionType` | `2` | Acción por defecto al reportar un nombre: `1` solo reporte, `2` namelock, `3` baneo. |

### 6. Personajes, Account Manager, Rookgaard y login

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `accountManager` | `true` | Activa el Account Manager dentro del juego para crear cuentas y personajes (desactívalo si usas un AAC). |
| `namelockManager` | `false` | Permite a los jugadores con namelock elegir un nuevo nombre desde el Account Manager. |
| `generateAccountNumber` | `true` | Genera automáticamente un número de cuenta aleatorio en el Account Manager. |
| `newPlayerDefaultTownId` | `1` | ID de la ciudad por defecto asignada a personajes creados en el Account Manager. |
| `newPlayerSpawnPosX` | `0` | Coordenada `X` inicial para personajes nuevos (`0` usa el templo de `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosY` | `0` | Coordenada `Y` inicial para personajes nuevos (`0` usa el templo de `newPlayerDefaultTownId`). |
| `newPlayerSpawnPosZ` | `0` | Piso `Z` inicial para personajes nuevos (`0` usa el templo de `newPlayerDefaultTownId`). |
| `newPlayerLevel` | `1` | Nivel inicial de los personajes creados en el Account Manager. |
| `newPlayerMagicLevel` | `0` | Magic Level inicial de los personajes creados en el Account Manager. |
| `newPlayerChooseVoc` | `false` | Permite elegir vocación al crear un personaje en el Account Manager. |
| `newPlayerChooseTown` | `false` | Permite elegir la ciudad inicial al crear un personaje en el Account Manager. |
| `onePlayerOnlinePerAccount` | `true` | Permite solo un personaje conectado por cuenta a la vez. |
| `allowClones` | `0` | Permite inicios de sesión simultáneos con el mismo personaje (`0` desactiva). |
| `displayOnOrOffAtCharlist` | `false` | Muestra `(Online)` o `(Offline)` junto a cada personaje en la lista de login. |
| `allowChangeOutfit` | `true` | Permite que los jugadores cambien su outfit desde el cliente. |
| `allowChangeColors` | `true` | Permite que los jugadores cambien los colores del outfit. |
| `allowChangeAddons` | `true` | Permite que los jugadores activen o quiten addons desbloqueados. |
| `disableOutfitsForPrivilegedPlayers` | `false` | Desactiva el cambio de outfit para personajes con privilegios de staff. |
| `addonsOnlyPremium` | `true` | Restringe los addons de outfit solo a cuentas premium. |
| `changeOutfit` | `500` | Intervalo mínimo (ms) entre cambios de outfit para evitar spam. |
| `ghostModeInvisibleEffect` | `false` | Muestra un efecto mágico al activar o desactivar el modo Ghost (`/ghost`). |
| `ghostModeSpellEffects` | `true` | Muestra los efectos de hechizos lanzados por personajes en modo Ghost. |
| `separateVipListPerCharacter` | `false` | Mantiene listas VIP independientes por personaje en lugar de compartidas en la cuenta. |
| `vipListDefaultLimit` | `20` | Cantidad máxima de contactos VIP para cuentas gratuitas. |
| `vipListDefaultPremiumLimit` | `100` | Cantidad máxima de contactos VIP para cuentas premium. |
| `useRookSystem` | `false` | Activa el sistema de envío a Rookgaard cuando el jugador baja del nivel mínimo. |
| `rookLevelToGetRooked` | `0` | Nivel en el que el personaje regresa a Rookgaard al morir (`0` desactiva). |
| `rookLevelToLeaveRook` | `0` | Nivel mínimo configurado para salir de Rookgaard. |
| `rookTownId` | `0` | ID de la ciudad usada como destino de Rookgaard. |

### 7. Casas, alquiler y gremios

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `buyableAndSellableHouses` | `true` | Permite comprar, vender y transferir casas entre jugadores. |
| `houseNeedPremium` | `true` | Exige cuenta premium para comprar o mantener una casa. |
| `bedsRequirePremium` | `true` | Exige cuenta premium para dormir en camas dentro de casas. |
| `levelToBuyHouse` | `1` | Nivel mínimo necesario para comprar una casa. |
| `housesPerAccount` | `0` | Límite de casas por cuenta (`0` sin límite). |
| `housePriceEachSquare` | `1000` | Precio en oro por sqm usado para calcular el valor de una casa. |
| `houseRentPeriod`* | `"monthly"` | Periodicidad del cobro de alquiler: `daily`, `weekly`, `monthly`, `yearly` o `never`. |
| `houseRentAsPrice` | `false` | Usa el valor de alquiler del mapa como precio de compra de la casa. |
| `housePriceAsRent` | `false` | Usa el precio calculado de la casa también como alquiler periódico. |
| `houseCleanOld` | `0` | Tiempo (s) de inactividad del dueño tras el cual la casa se libera automáticamente (`0` desactiva). |
| `guildHalls`* | `false` | Habilita las guildhalls (casas vinculadas a gremios). |
| `useHouseDataStorage` | `true` | Guarda los objetos de las casas en formato binario (`house_data`) en lugar de fila por objeto. |
| `houseDataStorage` | `"binary"` (si `useHouseDataStorage = true`) | Formato de guardado de casas (`binary`, `binary-tilebased` o `relational`) cuando se omite `useHouseDataStorage`. |
| `houseProtection` | `false` | Impide que invitados comunes muevan objetos dentro de la casa sin permiso explícito. |
| `houseSkipInitialRent` | `false` | Omite el cobro del primer alquiler al comprar una casa. |
| `ingameGuildManagement` | `true` | Activa los comandos de creación y gestión de gremios dentro del juego (`!createguild`, `!joinguild`). |
| `levelToFormGuild` | `8` | Nivel mínimo necesario para fundar un gremio dentro del juego. |
| `premiumDaysToFormGuild` | `0` | Días de cuenta premium exigidos para fundar un gremio (`0` desactiva). |
| `guildNameMinLength` | `4` | Longitud mínima en caracteres permitida para el nombre de un gremio. |
| `guildNameMaxLength` | `20` | Longitud máxima en caracteres permitida para el nombre de un gremio. |

### 8. Chat, canales, comercio, party, depot y objetos

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `maxMessageBuffer` | `4` | Límite del búfer de mensajes antes de silenciar al jugador por spam (`0` desactiva). |
| `prefixChannelLogs` | `""` | Prefijo añadido a los archivos de log de canales públicos. |
| `experienceShareRadiusX` | `30` | Distancia máxima horizontal (`X`) entre miembros de la party para compartir experiencia. |
| `experienceShareRadiusY` | `30` | Distancia máxima vertical (`Y`) entre miembros de la party para compartir experiencia. |
| `experienceShareRadiusZ` | `1` | Diferencia máxima de pisos (`Z`) entre miembros de la party para compartir experiencia. |
| `experienceShareLevelDifference` | `2/3` | Proporción mínima de nivel respecto al miembro más alto para compartir experiencia (por defecto `2/3`). |
| `extraPartyExperienceLimit` | `20` | Tope porcentual de la bonificación de experiencia por tamaño de party. |
| `extraPartyExperiencePercent` | `5` | Porcentaje de experiencia extra añadido por cada miembro adicional en la party. |
| `experienceShareActivity` | `120000` | Tiempo (ms) sin combate ni curación antes de pausar la experiencia compartida de la party. |
| `tradeLimit` | `100` | Número máximo de objetos permitidos en una ventana de intercambio seguro entre jugadores. |
| `onBuy` | `500` | Intervalo mínimo (ms) entre compras en tiendas de NPCs. |
| `onSell` | `500` | Intervalo mínimo (ms) entre ventas en tiendas de NPCs. |
| `defaultDepotSize` | `500` | Límite de objetos en el depot por defecto para cuentas gratuitas. |
| `defaultDepotSizePremium` | `1000` | Límite de objetos en el depot por defecto para cuentas premium. |
| `useCapacity` | `true` | Activa la comprobación de capacidad (cap) al recoger, comprar o recibir objetos. |
| `playerQueryDeepness` | `0` | Profundidad de comprobación de contenedores anidados en consultas de objetos (`0` mantiene el valor estándar). |
| `timeBetweenActions` | `200` | Intervalo mínimo (ms) entre acciones comunes de uso o movimiento de objetos. |
| `timeBetweenExActions` | `1000` | Intervalo mínimo (ms) entre acciones extendidas (como usar un objeto sobre otro objetivo). |
| `timeBetweenCustomActions` | `0` | Intervalo mínimo (ms) para acciones personalizadas de scripts (`0` desactiva). |
| `hotkeyAimbotEnabled` | `true` | Permite usar objetos y runas sobre objetivos mediante hotkeys del cliente. |
| `checkCorpseOwner` | `true` | Impide que otros jugadores abran el cuerpo de un monstruo antes del dueño del loot durante unos segundos. |
| `monsterLootMessage` | `3` | Destino del mensaje de loot: `0` desactivado, `1` solo party, `2` solo jugador, `3` party o jugador. |
| `monsterLootMessageType` | `25` | Tipo de mensaje del cliente 8.60 usado para anuncios de loot (por ejemplo `25` para el canal de servidor). |

### 9. Monstruos, summons, hechizos y runtime Lua

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `deSpawnRange` | `2` | Distancia vertical en pisos a partir de la cual desaparece un monstruo alejado de su spawn. |
| `deSpawnRadius` | `50` | Radio en casillas desde su punto de origen a partir del cual desaparece un monstruo. |
| `allowBlockSpawn` | `false` | Permite que la presencia de jugadores en pantalla bloquee el respawn de esa zona. |
| `monsterSpawnWalkback` | `false` | Hace que los monstruos vuelvan a su punto de spawn al perder objetivo en vez de desaparecer de inmediato. |
| `rateMonsterHealth` | `1` | Multiplicador global de la vida máxima de los monstruos. |
| `rateMonsterMana` | `1` | Multiplicador global del maná de los monstruos. |
| `rateMonsterAttack` | `1` | Multiplicador global del daño causado por monstruos. |
| `rateMonsterDefense` | `1` | Multiplicador global de la defensa de los monstruos. |
| `maxPlayerSummons` | `2` | Número máximo de criaturas invocadas al mismo tiempo por un jugador. |
| `teleportAllSummons` | `false` | Teletransporta summons de jugadores y monstruos junto con su invocador al cambiar de zona o piso. |
| `teleportPlayerSummons` | `false` | Teletransporta solo los summons de jugadores junto con su dueño al cambiar de piso o usar teleports. |
| `formulaLevel` | `5.0` | Divisor de nivel usado en las fórmulas de daño y curación de hechizos de TFS 0.4. |
| `formulaMagic` | `1.0` | Factor de Magic Level usado en las fórmulas de daño y curación de hechizos de TFS 0.4. |
| `bufferMutedOnSpellFailure` | `false` | Suma carga al búfer de silencio del chat cuando un jugador falla al lanzar un hechizo. |
| `spellNameInsteadOfWords` | `false` | Muestra el nombre del hechizo en lugar de sus palabras al lanzarlo. |
| `emoteSpells` | `false` | Muestra los hechizos lanzados en texto naranja de emote en vez del chat normal. |
| `unifiedSpells` | `false` | Activa reglas unificadas de coincidencia de hechizos (compatibilidad `r3749`–`r3973`). |
| `disableLuaErrors` | `false` | Suprime la impresión de errores de ejecución de scripts Lua en la consola. |

### 10. Protección de red, PROXY protocol y antiabuso (opt-in OTZ)

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `maxPacketsPerSecond`* | `0` | Límite de paquetes por segundo por sesión de cliente (`0` desactiva; entero Lua). |
| `maxConnectionsPerIP`* | `0` | Límite de conexiones TCP simultáneas por IP en todos los puertos (`0` desactiva; entero Lua). |
| `maxConnections`* | `0` | Límite global de conexiones TCP simultáneas en el servidor (`0` desactiva; entero Lua). |
| `firstPacketTimeoutMs`* | `0` | Plazo máximo (ms) para recibir el primer paquete tras conectar (`0` desactiva; entero Lua). |
| `readTimeoutMs`* | `0` | Plazo máximo (ms) de lectura de paquetes posteriores por conexión (`0` desactiva; entero Lua). |
| `writeTimeoutMs`* | `0` | Plazo máximo (ms) de escritura de respuestas hacia el cliente (`0` desactiva; entero Lua). |
| `proxyProtocol`* | `false` | Acepta encabezados PROXY protocol detrás de un proxy confiable (requiere `proxyTrustedCIDRs`; booleano Lua `true`/`false`). |
| `proxyTrustedCIDRs`* | `""` | Lista CSV de rangos CIDR confiables autorizados para PROXY protocol (ej.: `"192.0.2.10/32"`). |
| `loginBlockSameProtocol` | `false` | Rechaza intentos de login superpuestos en la misma conexión. |
| `enforceOutfitColorMax` | `false` | Rechaza paquetes de cambio de outfit con índices de color fuera de la paleta 8.60. |
| `accountManagerMaxAccountsPerIP` | `0` | Límite de cuentas creadas en el Account Manager por IP en la ventana configurada (`0` desactiva; entero Lua). |
| `accountManagerWindowSeconds` | `3600` | Duración de la ventana (s, `>= 1`) para contar `accountManagerMaxAccountsPerIP` (entero Lua). |
| `inviteExhaustMs` | `0` | Intervalo mínimo (ms) entre invitaciones de party para evitar spam (`0` desactiva; entero Lua). |
| `reservedNamePatterns` | `""` | Lista CSV de patrones de nombres reservados (ej.: `"Game Master,Support"`) bloqueados al crear personajes. |
| `forbiddenNames`* | `""` | Lista CSV de términos prohibidos en nombres creados desde el Account Manager (cadena Lua). |
| `deletePlayersWithMonsterName`* | `false` | Bloquea la creación de personajes con nombres iguales a los de monstruos cargados (booleano Lua `true`/`false`). |
| `antiAdvertising`* | `false` | Activa el filtro de publicidad en el chat según `antiAdvertisingList` (booleano Lua `true`/`false`). |
| `antiAdvertisingShadowMute`* | `true` (con `antiAdvertising`) | Oculta en silencio los mensajes bloqueados a otros jugadores manteniéndolos visibles para el emisor (booleano Lua `true`/`false`). |
| `antiAdvertisingList`* | `""` | Lista CSV de dominios o textos bloqueados por el filtro antipublicidad (ej.: `".com,.net,.org"`). |
| `antiAdvertisingNormalize` | `false` | Normaliza acentos, espacios y símbolos disfrazados antes de evaluar `antiAdvertisingList` (booleano Lua `true`/`false`). |

### 11. AutoLoot, Cast System y jugabilidad opcional (opt-in OTZ)

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `autoLootEnabled`* | `false` | Activa la recolección automática de loot al derrotar monstruos (booleano Lua `true`/`false`). |
| `autoLootMaxItems`* | `10` | Cantidad máxima (`0`–`40`) de objetos en la lista de AutoLoot para cuentas gratuitas (entero Lua). |
| `autoLootMaxItemsPremium`* | `20` | Cantidad máxima (`autoLootMaxItems`–`40`) de objetos en la lista de AutoLoot para cuentas premium (entero Lua). |
| `autoLootStorageKey`* | `9000000` | Clave base de storage del jugador (`1`–`2147483647`, fuera del rango reservado) usada por AutoLoot (entero Lua). |
| `autoLootMoneyIds`* | `""` | Lista CSV de IDs de monedas recolectadas automáticamente (ej.: `"2148,2152,2160"`; cadena Lua). |
| `enableCast` | `true` | Activa el Cast System nativo para transmitir partidas a espectadores. |
| `castMaxViewers`* | `0` | Límite de espectadores simultáneos por transmisión (`0`–`255`; `0` sin tope extra; entero Lua). |
| `castChatIntervalMs`* | `0` | Intervalo mínimo (ms, `0`–`60000`) entre mensajes de espectadores en el chat del Cast (`0` desactiva; entero Lua). |
| `castStableModeration`* | `false` | Aplica silencios del Cast por espectador activo en lugar de solo por IP (booleano Lua `true`/`false`). |
| `castExpBonusPercent`* | `0` | Bonificación porcentual (`0`–`100`) de experiencia mientras el jugador transmite en Cast (entero Lua). |
| `antiPushDelay` | `0` | Intervalo mínimo (ms) al mover objetos en el suelo o bajo el personaje para frenar el anti-push (`0` desactiva; entero Lua). |
| `useMaxAbsorbAll`* | `false` | Activa el tope combinado de absorción de daño definido en `maxAbsorbPercent` (booleano Lua `true`/`false`). |
| `maxAbsorbPercent`* | `100` | Porcentaje máximo (`0`–`100`) de absorción total de daño cuando `useMaxAbsorbAll = true` (entero Lua). |
| `monsterWalkFields`* | `false` | Permite a los monstruos cruzar campos de daño sin las restricciones habituales (aplica si `monstersCanWalkInFields` es `false`; booleano Lua `true`/`false`). |
| `monstersCanWalkInFields`* | `false` | Aplica las flags de cruce de campos de cada monstruo (`canWalkOn*`) o reacción al daño al trazar ruta (prevalece sobre `monsterWalkFields`; booleano Lua `true`/`false`). |
| `modifyDamageInK`* | `false` | Abrevia valores altos de daño en formato compacto (`k`) al mostrarlos (booleano Lua `true`/`false`). |

### 12. Observabilidad, logs, codificación y claves de datapack (`r3777`)

| Clave | Por defecto | Para qué sirve |
|---|---|---|
| `runFile`* | `""` | Ruta donde el servidor escribe su PID mientras se ejecuta. Vacío, `0`, `false` o `no` lo desactivan. |
| `outputLog`* | `""` | Archivo de salida de consola (relativo a `logsDirectory` o ruta absoluta). Vacío, `0`, `false` o `no` lo desactivan. |
| `truncateLogOnStartup`* | `true` | Limpia el archivo `outputLog` en cada inicio en lugar de añadir al final. |
| `displayPlayersLogging` | `true` | Registra en la consola cuando los jugadores entran o salen del servidor. |
| `metricsListen`* | `""` | Dirección HTTP `IP:puerto` para `/healthz` y `/metrics` (exige una IP unicast explícita, ej.: `"127.0.0.1:9090"`; vacío desactiva; cadena Lua). |
| `enablePprof`* | `false` | Expone los endpoints `/debug/pprof/` en el servidor HTTP de `metricsListen` para diagnóstico puntual (booleano Lua `true`/`false`). |
| `slowScriptThresholdMs`* | `0` | Registra en el log los callbacks Lua que superen esta duración en ms (`0` desactiva; entero Lua). |
| `slowTickThresholdMs`* | `0` | Registra en el log los ticks del bucle principal que superen esta duración en ms (`0` desactiva; entero Lua). |
| `clientEncoding` | `"raw"` | Codificación de texto en la conexión 8.60: `"raw"` conserva los bytes originales; `"latin1"` convierte a ISO-8859-1 para clientes clásicos (cadena Lua). |
| `advancedFragList` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): muestra la lista detallada de frags en el comando `!frags`. |
| `deathLostPercent` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): porcentaje base de pérdida de experiencia, Magic Level y skills al morir. |
| `displayGamemastersWithOnlineCommand` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): incluye a los gamemasters en el listado del comando `!online`. |
| `idleKickTime` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): tiempo (ms) de inactividad antes de desconectar al jugador (ej.: `15 * 60 * 1000`). |
| `idleWarningTime` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): tiempo (ms) de inactividad antes de enviar el aviso de desconexión (ej.: `14 * 60 * 1000`). |
| `loginMessage` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): mensaje de bienvenida mostrado al jugador al entrar al mundo. |
| `maxDeathRecords` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): número máximo de muertes recientes conservadas por jugador. |
| `reportsExpirationAfterReads` | Datapack (`getConfigValue`) | Clave de datapack (`r3777`): cantidad de lecturas tras las cuales expira un reporte de infracción. |

## Aliases heredados de compatibilidad (`r3749`–`r3973`)

Para mantener compatibilidad con archivos `config.lua` de distintas revisiones de TFS 0.4, OTZ acepta los `20` nombres heredados siguientes cuando no se define la clave canónica correspondiente. Al ejecutar `otz --check`, el servidor avisa si detecta algún alias heredado para facilitar la limpieza.

| Alias heredado | Clave canónica |
|---|---|
| `newPlayerTownId` | `newPlayerDefaultTownId` |
| `showHealthChange` | `showHealingDamage` |
| `showHealthChangeForPlayers` | `showHealingDamage` |
| `showHealthChangeForMonsters` | `showHealingDamageForMonsters` |
| `healthChangeColor` | `healthHealingColor` |
| `manaChangeColor` | `manaHealingColor` |
| `showManaChangeForPlayers` | `showManaChange` |
| `ipBanLength` | `ipBanishmentLength` |
| `rateSpawnMin` (ver sección 4) | `rateSpawn` |
| `rateSpawnMax` (ver sección 4) | `rateSpawn` |
| `fragsToRedSkull` | `dailyFragsToRedSkull` |
| `fragsSecondToRedSkull` | `weeklyFragsToRedSkull` |
| `fragsThirdToRedSkull` | `monthlyFragsToRedSkull` |
| `fragsToBlackSkull` | `dailyFragsToBlackSkull` |
| `fragsSecondToBlackSkull` | `weeklyFragsToBlackSkull` |
| `fragsThirdToBlackSkull` | `monthlyFragsToBlackSkull` |
| `fragsToBanishment` | `dailyFragsToBanishment` |
| `fragsSecondToBanishment` | `weeklyFragsToBanishment` |
| `fragsThirdToBanishment` | `monthlyFragsToBanishment` |
| `fragsLimit` | `fragsFirstLimit` |
