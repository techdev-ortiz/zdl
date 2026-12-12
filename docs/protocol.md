# Protocolo del canal de control de zdl

Este documento describe el canal de control entre `zdl` y `zdl-server`.
El canal lleva el saludo, la licencia y, más adelante, el plan de descarga.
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

`protocol.MaxFrameSize` es 141. Si un mensaje no cabe, se rechaza con
`protocol.ErrOversize` antes de salir. Un dominio más largo reduce el espacio;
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
compartido       = X25519(efímera_cliente, efímera_servidor)
compartido_fijo  = X25519(efímera_cliente, fija_servidor)
secreto          = compartido || compartido_fijo
sal              = efímera_cliente_pub || efímera_servidor_pub
clave_c2s        = HKDF(secreto, sal, "zdl-c2s-v1", 32)
clave_s2c        = HKDF(secreto, sal, "zdl-s2c-v1", 32)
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

## 5. Reintento e identificador de mensaje

Cada mensaje lleva un `id_mensaje` de 8 bytes aleatorios. Si se pierde la
respuesta:

1. El cliente repite el mismo `id_mensaje` con una secuencia nueva.
2. El servidor reconoce el identificador, no repite el trabajo y vuelve a
   cifrar la misma respuesta con una secuencia nueva.

El servidor guarda las últimas 64 respuestas de cada sesión. Un reintento no
cambia el resultado ni duplica efectos.

El cliente intenta hasta 3 veces antes de devolver `ErrNoResponse`.

## 6. Tipos de mensaje

| Código | Nombre | Dirección |
|---|---|---|
| `0x10` | saludo | cliente → servidor |
| `0x11` | respuesta al saludo | servidor → cliente |
| `0x30` | latido | cliente → servidor |
| `0x31` | respuesta al latido | servidor → cliente |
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

## 7. Licencias

El servidor comprueba la licencia en su base de datos al recibir el saludo:

- Si la clave no existe, no está activa o está revocada, responde error 2.
- Si la licencia no tiene equipo, la ata a la huella recibida.
- Si ya tiene otro equipo, responde error 2.
- No caduca. Se revoca desde el panel o con `zdl-server license revoke`.

El cliente no decide nada sobre la licencia: solo recibe el resultado. La
restricción vive solo en el servidor.

## 8. Versión del protocolo

`protocol.Version` es 1. Un número de versión distinto en la cabecera devuelve
`crypto.ErrVersion` y la sesión no se abre.
