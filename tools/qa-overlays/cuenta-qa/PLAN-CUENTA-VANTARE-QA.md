# Plan: cuenta administradora dedicada `vantare-qa` (solo SSH)

**Estado (2 de diciembre de 2026):** la cuenta `vantare-qa` **ya existe** en el PC de Isaac; la creó la raíz con la versión `d3fdc315…` de `crear-cuenta-qa.ps1` (ver la tabla) y la verificó. Este directorio guarda los scripts y este plan **en el repositorio** para poder revisarlos, pero **nada de esto lo ejecuta ni lo prueba ningún agente en el PC** (ver «Qué se ha comprobado y cómo»). `quitar-cuenta-qa.ps1` sigue sin ejecutarse.

| Script | SHA-256 |
|---|---|
| `crear-cuenta-qa.ps1` | `e318e07ed8513564b1e12b5c73bbd961c3143f731c4cc0d88e15b9e452454ec4` |
| `crear-cuenta-qa.ps1` (**versión ejecutada** en el PC por la raíz; ya no está en el repositorio) | `d3fdc315833ad99c39323126157d16be3a5bb440ecbf814f311f5aeac727aedb` |
| `quitar-cuenta-qa.ps1` | `c4c2947c0bbe0dacb390b8688c1ea788bd011fe8d0c32e8efdee7ad787bd0914` |

La cuenta se creó con la versión `d3fdc315…`; la versión del repositorio añade la corrección de abajo («Revisión Opus del delta») y **no se ha ejecutado**. Las dos solo se diferencian en cómo añaden la clave y en el estado que guardan.

Notas de las filas: la primera de `crear` es la del repositorio; la «versión ejecutada» es `d3fdc315…`. La primera versión de `quitar` (`278a7dc5…`) se descartó por el fallo de abajo.

`PROBAR_CUENTA_QA.ps1` comprueba que estos hashes coinciden con los ficheros: si se cambia un script hay que cambiar aquí el hash y volver a validarlo en el PC.

Los dos scripts tienen un modo `-Seco` de solo lectura, donde se detienen en sus requisitos sin cambiar nada.

## Qué pasó al crearla en el PC real

Dos fallos de la primera versión, ya corregidos en la versión de arriba:

1. **Descripción de más de 48 caracteres.** `New-LocalUser` rechaza una `-Description` larga. Ahora es `Solo SSH con clave del servidor; sin consola` (44 caracteres).
2. **Verificación de los derechos por nombre o por SID.** Tras `secedit /configure`, `secedit /export` escribe el **nombre** de la cuenta (`vantare-qa`) en la línea del derecho, no `*S-1-5-21-…`. La verificación solo buscaba el SID y daba «derecho sin aplicar» aunque el derecho estaba aplicado. Ahora acepta el SID (`*S-…`) **o** el nombre.

## Qué se ha comprobado y cómo

- **Sintaxis:** `PROBAR_CUENTA_QA.ps1` analiza los dos scripts con el analizador de Windows PowerShell 5.1 (la versión que corre en el PC) y exige `#requires -Version 5.1`, solo ASCII y que la descripción no pase de 48 caracteres.
- **Verificación de derechos:** la prueba extrae del propio script la expresión regular que verifica `SeDenyInteractiveLogonRight` y `SeDenyRemoteInteractiveLogonRight` y comprueba que acepta el SID, acepta el nombre, y rechaza una línea sin la cuenta, otra cuenta con nombre parecido (`vantare-qa2`) y otro SID que solo comparte prefijo.
- **Sonda 2** (solo lectura, ya ejecutada por la raíz como `vantare-qa` por SSH): validó el diseño del controlador elevado de `DISENO.md`.
- **Pendiente de verificar en el PC (paquete 6):** que el planificador de tareas pueda lanzar el trabajador Limited de `isaac` con la ruta absoluta del alias `pwsh.exe` del perfil de `isaac` (el `pwsh` de la tienda no se puede lanzar desde `vantare-qa`), el token elevado completo y la vigilancia del controlador desde la tarea Limited.

## Revisión Opus del delta (2-dic-2026): lo corregido en `crear` y `quitar`

1. **`quitar` no quitaba los derechos.** Mientras la cuenta existe, `secedit /export` escribe su **nombre** (`vantare-qa`), no `*S-…`. El filtro por `*SID` no la quitaba, la comprobación buscaba otra vez `*SID` y daba «derechos=quitados» en falso, y `Remove-LocalUser` dejaba el SID huérfano en las dos denegaciones. Ahora cada valor se compara por **SID** (el nombre de la cuenta o `NTAccount.Translate`), la comprobación acepta nombre o SID, se mira el `$LASTEXITCODE` del export final y los derechos se vuelven a quitar y comprobar **después** de borrar la cuenta (donde `secedit` exporta el SID huérfano).
2. **Salto de línea en `administrators_authorized_keys`.** `crear` usaba `Add-Content`, que no añade salto delante: si el fichero no acababa en salto, la clave nueva se pegaba a la de `isaac`, y el filtro por sufijo de `quitar` habría borrado esa línea entera dejando a `isaac` sin clave SSH. Ahora `crear` añade el salto si falta y guarda la **línea exacta** en `estado.json` (`linea_clave`); `quitar` borra **solo** esa línea (o, si el estado es el de la versión ejecutada, que no la guardaba, una única línea con la forma exacta `[from="IP" ]tipo clave vantare-qa-servidor`). Si hay una línea con la marca que no es exactamente esa (pegada a otra clave), aborta sin tocar nada.
3. **Caso observado en el PC real** (lectura de la raíz): `administrators_authorized_keys` tenía 97 bytes, una línea, acaba en salto, sin BOM, y `clave_anadida=false` en el estado. El script es robusto igualmente.

`PROBAR_CUENTA_QA.ps1` y `ESCENARIOS_CUENTA_QA.ps1` lo prueban en Windows PowerShell 5.1 con ficheros de prueba y un `secedit` de prueba (nada toca el sistema), con mutaciones que deben fallar: sin salto previo, borrado por sufijo, solo por SID y sin mirar el código de salida del export.

## Riesgo residual: la clave del servidor compartida con `isaac`

Si la clave del servidor ya estaba en `administrators_authorized_keys` (`present`), `crear` no añade línea y por tanto **no se le aplica `from="IP"`**: esa clave sirve para **todas** las cuentas administradoras, incluida `isaac`. Que `isaac` no se use como usuario SSH es una **regla de la herramienta** (`TANDA.ps1` solo admite `vantare-qa`), **no una regla del sistema**. Las barreras del sistema son opcionales y decide Isaac: `AllowUsers vantare-qa …` o `DenyUsers isaac` en `sshd_config`, o quitar la clave de `isaac`.

## Por qué

Hoy todo lo elevado por SSH corre como `isaac`. Su `HKCU\Environment`, su `Volatile Environment`, sus módulos de `Documents` y su perfil los puede escribir cualquier proceso de integridad media de `isaac`, y sshd monta esa sesión con ellos. Con una cuenta **sin inicio de sesión interactivo**, nada de `isaac` escribe en el perfil ni en el HKCU de `vantare-qa`. Así se cierra el vector de entorno que señaló Opus sin depender de sanear variables, aunque el saneado se mantiene como defensa.

## Cómo se crea (`crear-cuenta-qa.ps1`, en el PC, consola elevada)

1. **Requisitos:**
   - token de Administradores por SID `S-1-5-32-544`;
   - sshd en `C:\WINDOWS\System32\OpenSSH` (dato de hoy);
   - `sshd_config` con `Match Group administrators` y `AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys`;
   - la cuenta no existe (no se reutiliza).
2. **Cuenta:** `New-LocalUser vantare-qa` con una **contraseña aleatoria de 64 bytes que no se guarda ni se imprime**, así que es inutilizable. sshd autentica por clave con S4U y no la necesita. No caduca y no se puede cambiar.
3. **Administradores:** `Add-LocalGroupMember -SID S-1-5-32-544`.
4. **Derechos de usuario** (secedit con SIDs): `SeDenyInteractiveLogonRight` y `SeDenyRemoteInteractiveLogonRight`. La cuenta no entra ni en consola ni por Escritorio remoto. El inicio de sesión de red (SSH) sigue permitido.
5. **Oculta en la pantalla de inicio:** `HKLM\…\Winlogon\SpecialAccounts\UserList\vantare-qa = 0`.
6. **Clave del servidor:** se añade a `C:\ProgramData\ssh\administrators_authorized_keys` con marca `vantare-qa-servidor` y, opcionalmente, `from="<IP Tailscale del servidor>"`. El fichero queda sin herencia, con SYSTEM y Administradores en control total y propietario Administradores. **Atención:** si la clave del servidor **ya** está en ese fichero (hoy se usa para `isaac`), vale para **todas** las cuentas administradoras. El script lo detecta y lo informa.
7. **Estado:** se guarda en `C:\ProgramData\VantareQA-cuenta\estado.json` (solo administradores), para quitar exactamente lo añadido. El perfil `C:\Users\vantare-qa` se crea en el primer acceso SSH. Comprobación posterior, solo lectura: `whoami /groups` debe mostrar nivel de integridad alto.

## Cómo se quita (`quitar-cuenta-qa.ps1`)

Deshace en orden y verificando cada paso:
1. la línea de clave **solo si la añadió** `crear` (si ya estaba, no se toca, porque la usa `isaac`);
2. el SID en los dos derechos de denegación;
3. el valor de `UserList`;
4. el perfil `C:\Users\vantare-qa`, mediante `Win32_UserProfile` (aborta si está cargado por una sesión SSH abierta);
5. la cuenta;
6. el estado.

Termina comprobando que no queda nada.

## Qué cambia en TANDA (PR aparte, tras el OK)

- **SSH, scp y preflight:** `isaac@100.83.142.118` pasa a `vantare-qa@100.83.142.118` (`$Pc`). `-Usuario isaac` se mantiene: es el usuario de la **sesión interactiva** y el principal de la tarea Limited del trabajador.
- **Preflight:** `Win32_ComputerSystem.UserName` y `explorer.exe` siguen dando el usuario de la consola, sea cual sea el usuario SSH, así que la sesión única de `isaac` se comprueba igual. La inactividad real la sigue leyendo la tarea Limited del trabajador (`Assert-TandaUnattended`).
- **SIDs en la disposición:** el SID del trabajador **ya no es** el del usuario SSH. Se obtiene del propietario de `explorer.exe` de la sesión interactiva (`GetOwnerSid`), sin nombres.
  - `C:/VantareQA`, la tanda, el kit, el árbol elevado y `salida-elevada`: propietario Administradores. Escriben SYSTEM y Administradores (incluida `vantare-qa`); `isaac` solo lee.
  - `evidence`, `qa-core`, `measurement-qa` y `diagnostico`: modificación para el SID de `isaac`.
- **Tarea del trabajador:** `vantare-qa` (administrador) registra la tarea Limited e Interactive de `isaac`, igual que hoy. El sampler elevado lo lanza el controlador desde la sesión SSH de `vantare-qa` (DISENO.md): sin tarea Highest.
- **`-SoloCadena`:** sin cambios funcionales. El paso del sampler pasa a ser «controlador listo» y la sonda de presentación, cuando haga falta, usa el mismo canal.

## Riesgos nuevos y qué los acota

- **La cuenta administradora existe mientras no se quite.** La acotan:
  - sin inicio de sesión de consola ni RDP (derechos de denegación);
  - contraseña inutilizable, no guardada;
  - solo la clave del servidor, opcionalmente limitada con `from="IP"`;
  - oculta en el inicio de sesión;
  - un script de retirada verificado.
- **La clave del servidor compartida con `isaac`:** si ya está en `administrators_authorized_keys`, también entra como `isaac`. Hay dos endurecimientos opcionales, que Isaac decide:
  - `AllowUsers vantare-qa <otros>` o `DenyUsers isaac` en `sshd_config`;
  - quitar la clave de `isaac`.
- **Token elevado por SSH:** hay que verificar en el primer acceso (solo lectura) que `vantare-qa` recibe el token completo, igual que hoy `isaac`.
- **El HKCU de `vantare-qa`** solo lo escribe la propia cuenta, ya elevada.

## Alternativa si Isaac dice que no (también necesita su OK)

Solo HKLM: `DefaultShell=C:\Windows\System32\cmd.exe` y `DefaultShellCommandOption="/d /e:on /v:off /c"`, que fijan cmd sin AutoRun y con expansión retardada desactivada para todo acceso SSH. Se mantiene el saneado de entorno por lista cerrada de DISENO.md y sonda2. El entorno de `isaac` sigue llegando a la sesión: el saneado es la única barrera y queda el riesgo residual documentado (perfilador entre comprobación y arranque).
