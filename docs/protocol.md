# Protocolo del canal de control de zdl

Este documento describe el canal de control entre `zdl` y `zdl-server`.
El canal lleva el saludo, la licencia y el plan de descarga.
No lleva los bytes del archivo: las partes se bajan directo de cada página.

## 1. Transporte

El transporte está separado de la lógica. La interfaz `Transport` tiene un solo
método útil: `Exchange(ctx, consulta) (respuesta, error)`. Una consulta lleva un
mensaje y una respuesta lo contesta. El transporte no sabe qué hay dentro.

Implementaciones:

- **memoria**: para pruebas. Habla directo con el manejador del servidor.
- **DNS sobre TXT**: el canal real. La consulta viaja en el nombre (QNAME) y la
  respuesta en un registro TXT.

El `dnstun` existente se adaptará a esta interfaz en una tarea posterior.

### Codificación DNS

- El nombre de la consulta empieza por la etiqueta `_zdl`.
- Después vienen las etiquetas con la carga en base32 (sin relleno, minúsculas).
- El nombre termina con el dominio del servicio, por ejemplo `dns.techdev.cu`.
- Cada etiqueta tiene como máximo 63 caracteres.
- El nombre completo no puede pasar de 253 caracteres.
- La respuesta es un registro TXT con la carga partida en cadenas de 255 bytes.
- Los días de vida del registro son 0: nada se guarda en caché.

### Límite de tamaño por consulta TXT

Una consulta cabe en un nombre DNS, así que hay un límite duro:

| Pieza | Tamaño |
|---|---|
| Dominio `dns.techdev.cu` | 14 caracteres |
| Prefijo `_zdl.` | 5 caracteres |
| Nombre disponible para la carga | ~232 caracteres base32 |
| Carga útil máxima en base32 | ~145 bytes |
| Trama cifrada máxima del protocolo | 141 bytes |
| Contenido máximo de un mensaje | 96 bytes |

`protocol.MaxFrameSize` es 141. Un mensaje completo puede ser mucho más grande:
se parte en trozos (sección 5). Un dominio más largo reduce el espacio;
el transporte devuelve `transport.ErrTooLarge` si el nombre no cabe.

## 2. Claves

- **Clave fija del servidor**: par X25519 que se guarda en disco
  (`ZDL_KEY_PATH`, por defecto `zdl-key.txt`, permiso 600). El cliente la pide
  al abrir el canal con la consulta de arranque `ZDL-PUBKEY-REQ`; el servidor
  responde con los 32 bytes de su clave pública.
- **Claves efímeras**: cada sesión crea un par X25519 nuevo en cada lado.
- **Claves de sesión**: dos claves de 32 bytes, una por dirección.

Derivación, con HKDF-SHA256:

```
compartido    = X25519(efímera_cliente, efímera_servidor)
compartido_fijo = X25519(efímera_cliente, fija_servidor)
secreto       = compartido || compartido_fijo
sal           = efímera_cliente_pub || efímera_servidor_pub
clave_c2s     = HKDF(secreto, sal, "zdl-c2s-v1", 32)
clave_s2c     = HKDF(secreto, sal, "zdl-s2c-v1", 32)
```

La clave del sobre de apertura es `HKDF(X25519(cliente_efímera, servidor_fija),
"zdl-handshake-v1")`. Esa misma clave cifra el mensaje de apertura y la respuesta.

## 3. Apertura de sesión

La apertura usa dos consultas.

**Consulta 1, apertura del cliente** (`0x01`):

```
0x01 | efímera_cliente_pub (32) | nonce (24) | cifrado
```

El texto cifrado lleva, con XChaCha20-Poly1305 y el adicional
`"zdl-handshake-init"`:

```
versión (1) | largo_versión (1) | versión_cliente
```

**Consulta 2, respuesta del servidor** (`0x01`):

```
0x01 | nonce (24) | cifrado
```

Con el adicional `"zdl-handshake-ack"`:

```
versión (1) | efímera_servidor_pub (32) | largo (1) | versión_servidor |
estado (1) | id_sesión (8)
```

`estado` es 0 cuando el servidor acepta. Si no es 0, el cliente corta.
El identificador de sesión lo elige el servidor con 8 bytes aleatorios.

La clave efímera del cliente viaja en claro: el servidor no puede cifrar con una
clave que todavía no conoce. La autenticación de todo lo demás llega con el AEAD:
si el mensaje se manipula, el descifrado falla.

## 4. Marcos de sesión

Cada mensaje viaja en una sola trama cifrada y autenticada.

```
0x02 | id_sesión (8) | secuencia (8, big endian) | cifrado
```

Texto cifrado:

```
versión (1) | tipo (1) | id_mensaje (8) | largo_contenido (2) | contenido (0..96)
```

- Cifrado: XChaCha20-Poly1305.
- Nonce: 24 bytes, los 16 primeros a cero y los 8 últimos con la secuencia.
- Datos adicionales autenticados: los 17 bytes claros de la trama
  (`0x02 | id_sesión | secuencia`), así el identificador y el contador también
  quedan firmados.
- Cada dirección tiene su propia clave, por eso el contador no se repite.
- El receptor exige una secuencia mayor que la última vista. Un repetido
  devuelve `crypto.ErrSequence`.
- El receptor exige que el identificador de sesión coincida. Si no, devuelve
  `crypto.ErrSessionID`.
- Cualquier byte cambiado hace fallar la etiqueta de autenticación:
  `crypto.ErrDecrypt`.

Nada de lo que viaja está en claro salvo los campos que hacen falta para
enrutar y proteger el mensaje: prefijo, identificador de sesión y contador.
Dentro del cifrado van la licencia, la huella y cualquier dato del trabajo.

## 5. Mensajes grandes: fragmentación

Un mensaje completo pasa de 96 bytes (el plan con las direcciones y las
credenciales de cinco métodos, por ejemplo). Por eso todo mensaje va partido en
trozos, incluso los pequeños: un mensaje pequeño es un solo trozo.

Cada trozo viaja en una trama normal, con el tipo `0x40` (trozo). Su contenido
es:

```
tipo_mensaje (1) | total (2) | índice (2) | resumen SHA-256 (16) | datos (0..75)
```

- `tipo_mensaje`: el tipo del mensaje completo (`0x10`, `0x11`…).
- `total`: número de trozos, de 1 a 65535.
- `índice`: número de este trozo, desde 0.
- `resumen`: los primeros 16 bytes del SHA-256 del mensaje completo.
- `datos`: hasta 75 bytes.
- Límites: 96 bytes por trozo, 8 MB por mensaje completo.

El receptor junta los trozos por el `id_mensaje` de la trama. Aguanta trozos
fuera de orden y trozos repetidos. Cuando tiene todos:

1. Une los datos en orden de índice.
2. Calcula el SHA-256 y lo compara con el resumen. Si no coincide, descarta el
   mensaje y devuelve `protocol.ErrDigest`.

### Acuses y respuestas

- Por cada trozo el receptor contesta `0x41` (acuse) con el índice.
- El trozo que completa el mensaje se procesa y la respuesta empieza a viajar en
  la misma consulta, como `0x43` (trozo de respuesta).
- El cliente pide los trozos de respuesta que falten con `0x42` (petición de
  resultado), que lleva el índice.
- La respuesta también se parte con la misma cabecera y el mismo resumen.

### Pérdida y reintentos

- Un trozo sin respuesta se repite con el mismo `id_mensaje` y el mismo índice.
  El servidor lo reconoce por la trama y no repite el trabajo: si el mensaje ya
  está completo, vuelve a mandar el resultado.
- El cliente intenta cada trozo hasta 3 veces. Después corta con
  `ErrNoResponse`; nunca se queda esperando para siempre.
- El servidor guarda los mensajes a medias 5 minutos y las últimas 16 respuestas
  de cada sesión.

## 6. Reintento e identificador de mensaje

Cada mensaje lleva un `id_mensaje` de 8 bytes aleatorios. Si se pierde la
respuesta:

1. El cliente repite el mismo `id_mensaje` con una secuencia nueva.
2. El servidor reconoce el identificador, no repite el trabajo y vuelve a
   cifrar la misma respuesta con una secuencia nueva.

El servidor guarda las últimas 16 respuestas de cada sesión. Un reintento no
cambia el resultado ni duplica efectos.

El cliente intenta hasta 3 veces antes de devolver `ErrNoResponse`.

## 7. Tipos de mensaje

| Código | Nombre | Dirección |
|---|---|---|
| `0x10` | saludo | cliente → servidor |
| `0x11` | respuesta al saludo | servidor → cliente |
| `0x20` | eco (pruebas) | cliente → servidor |
| `0x30` | latido | cliente → servidor |
| `0x31` | respuesta al latido | servidor → cliente |
| `0x40` | trozo de mensaje | ambos |
| `0x41` | acuse de trozo | receptor → emisor |
| `0x42` | petición de trozo de respuesta | cliente → servidor |
| `0x43` | trozo de respuesta | servidor → cliente |
| `0x7f` | error | servidor → cliente |

**Saludo** (`0x10`): licencia (texto), huella del equipo (texto, 32 caracteres
hexadecimales), versión del cliente (texto).

**Respuesta al saludo** (`0x11`): versión del servidor (texto), autorizada
(1 byte), número de métodos (2 bytes), mensaje (texto).

**Error** (`0x7f`): código (1 byte) y mensaje (texto).

Códigos de error del servidor:

| Código | Significado | Código de salida del cliente |
|---|---|---|
| 1 | mensaje inválido | 1 |
| 2 | licencia no autorizada | 2 |
| 4 | sin métodos configurados | 4 |

## 8. Licencias

El servidor comprueba la licencia en su base de datos al recibir el saludo:

- Si la clave no existe, no está activa o está revocada, responde error 2.
- Si la licencia no tiene equipo, la ata a la huella recibida.
- Si ya tiene otro equipo, responde error 2.
- No caduca. Se revoca desde el panel o con `zdl-server license revoke`.

El cliente no decide nada sobre la licencia: solo recibe el resultado. La
restricción vive solo en el servidor.

## 9. Versión del protocolo

`protocol.Version` es 1. Un número de versión distinto en la cabecera devuelve
`crypto.ErrVersion` y la sesión no se abre.

## 10. Clave pública fijada del servidor

La consulta de arranque `ZDL-PUBKEY-REQ` viaja en claro: cualquiera puede
contestar con otra clave. Para que un atacante no se ponga en medio, el cliente
lleva grabada la clave pública del servidor de producción y la exige:

- Si la clave recibida es distinta, el cliente corta con un mensaje claro:
  «La clave pública del servidor no es la esperada». Muestra las dos huellas.
- Para desarrollo y pruebas, la variable `ZDL_ALLOW_SERVER_KEY` acepta otra
  clave, en hexadecimal. En producción no se define.
- `zdl test` muestra la huella de la clave del servidor en cuatro grupos de
  cuatro caracteres. Coincide con la que imprime `zdl-server keys show`.

La huella son los primeros 8 bytes del SHA-256 de la clave pública, en
hexadecimal y en mayúsculas.

## 11. Trabajos de descarga

El canal DNS solo lleva preguntas y respuestas cortas, así que el cliente pide
el plan y luego baja las partes por HTTP, directo de cada página.

| Código | Nombre | Dirección |
|---|---|---|
| `0x50` | pedir trabajo | cliente → servidor |
| `0x51` | plan del trabajo | servidor → cliente |
| `0x52` | informe del cliente | cliente → servidor |
| `0x53` | cancelar trabajo | cliente → servidor |
| `0x54` | archivo completo | cliente → servidor |
| `0x55` | pedir sesión de un método | cliente → servidor |

`0x55` lleva el trabajo y el nombre del método. Contesta siempre con el plan
(`0x51`), nunca con un error de sesión: si el método no abre, el plan lo marca
caído.

### Flujo

1. `zdl <enlace>` manda `0x50` con el enlace, el trabajo a retomar (o vacío) y
   el número de partes en paralelo.
2. El servidor crea el trabajo y contesta un plan con estado `preparando`.
   Mientras tanto baja el archivo de internet, lo parte y publica las partes.
3. El cliente pregunta con `0x52` (sin partes fallidas) cada 200 ms hasta que
   el plan está `listo`.
4. El cliente baja cada parte por su `url` con la cookie de la sesión del
   método, que viene en el plan. Comprueba el tamaño, el SHA-256 de la parte y
   la escribe en su sitio del archivo. Si la página responde `403` o un aviso
   (JSON o HTML) en vez del archivo, el cliente manda `0x55` con el trabajo y el
   método, recibe el plan con una sesión nueva y reintenta esa parte una vez.
   Si el servidor tampoco puede abrir el método, el plan vuelve con ese método
   marcado caído (ver «El plan») y el cliente no espera más por sus partes.
5. Si una parte falla, manda `0x52` con la lista de partes fallidas. El
   servidor vuelve a publicar esas partes con otro método, sube la `revision`
   y devuelve el plan nuevo. El cliente reintenta solo esas partes: lo bajado
   no se pierde.
6. Al terminar, manda `0x54`. El servidor comprueba que todas las partes están
   listas, las borra de las páginas y deja el trabajo en `completado`.

### El plan

```
uid, nombre, hash del archivo completo, estado, mensaje, revisión,
tamaño, tamaño de parte, partes[], sesiones[]

parte:   número, posición, tamaño, hash SHA-256, método, url, estado
sesión:  método, dirección base, cookie, caído (1 byte)
```

La cookie de cada método (`OJSSID` en `revenfermeria`) viaja dentro del canal
cifrado, como la licencia. El servidor la mete en el plan cuando abre la cuenta
para publicar las partes, y el cliente la usa para bajar cada parte sin volver a
entrar en la página: no la pide otra vez.

`caído` vale 1 cuando el servidor ya no puede abrir ese método en este trabajo.
En ese caso la cookie va vacía y el plan lleva el aviso en su `mensaje`. El
cliente deja de pedir esas partes, avisa con `0x52` de las que fallaron y el
servidor las publica otra vez con otro método. Si no queda ningún método en pie,
responde el error `4` (ningún método responde) y el cliente corta.

`0x55` pide otra sesión cuando la cookie ya no vale. La respuesta es el plan
completo: con la sesión nueva, o con el método marcado caído. El cliente pide
una sesión nueva una sola vez por parte y nunca se queda esperando.

### Tamaño del plan

El plan viaja en trozos como cualquier mensaje grande. Cada trozo lleva 75 bytes
de plan (96 de contenido menos la cabecera de 21) y el mensaje completo puede
llegar a 8 MB, así que un plan pequeño son dos o tres trozos y uno grande se
parte sin más.

- El plan de preparación, sin partes, cabe en un solo trozo.
- El plan de un archivo de 20 MB en partes de 2 MB ocupa unos 1.5 KB.
- El rearmado usa el mismo camino que los demás mensajes: los trozos pueden
  llegar desordenados o repetidos, se comprueban con el resumen SHA-256 y cada
  trozo se reintenta hasta 3 veces.
- Un plan demasiado grande devuelve error y el cliente corta; nunca se queda a
  medias.

### Estados

- Trabajo: `preparando`, `listo`, `bajando`, `completado`, `cancelado`,
  `caducado`, `fallido`.
- Parte: `pendiente`, `lista`, `fallida`.

Un trabajo sin actividad durante 24 horas caduca: el servidor borra sus partes
de las páginas y lo anota en el registro. `zdl -c` retoma un trabajo empezado
con su identificador.
