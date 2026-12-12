# Método `revenfermeria`

Publica partes en la [Revista Cubana de Enfermería](https://revenfermeria.sld.cu),
una revista en Open Journal Systems (OJS) 3.3.0.18. La cuenta entra como autora
y guarda cada parte como un archivo PDF dentro de un envío abierto.

Todo lo de abajo se comprobó con peticiones reales contra el sitio el
12 de diciembre de 2026.

## Configuración de la cuenta

| Clave | Nombre | Obligatorio | Qué es |
|---|---|---|---|
| `url` | Dirección | no | Por defecto `https://revenfermeria.sld.cu/index.php/enf`. Si falta la ruta, se añade. |
| `usuario` | Usuario | sí | Cuenta de autora de la revista. |
| `clave` | Clave | sí | Clave de la cuenta. Se guarda cifrada en la base y no se muestra. |
| `envio` | Envío (opcional) | no | Número de un envío abierto que guarda las partes. Si queda vacío, el método busca el envío abierto de número más alto. |

La cuenta debe tener al menos un envío **abierto** (sin enviar). Un envío
cerrado no admite subidas de autoras.

## Flujo

La página redirige `https://revenfermeria.sld.cu/` a
`https://revenfermeria.sld.cu/index.php/enf` con un `302` y una cookie
`OJSSID`.

1. `GET /login` devuelve el formulario con un `csrfToken`.
2. `POST /login/signIn` con `csrfToken`, `username`, `password`, `source` y
   `remember=1`. Si la cuenta vale, responde `302` a `/submissions` y renueva
   `OJSSID`. Si no vale, responde `200` con el formulario otra vez.
3. `GET /submissions` devuelve el `csrfToken` de la sesión abierta.
4. `GET /api/v1/submissions` lista los envíos de la cuenta.
5. `POST /api/v1/submissions/{envio}/files` sube la parte.
6. `GET {url del archivo}` baja la parte.
7. `DELETE /api/v1/submissions/{envio}/files/{id}?stageId=1` borra la parte.

## Endpoints

### `GET /index.php/enf/login`

Sin cabeceras especiales. Devuelve `200` con el formulario y la cookie
`OJSSID`. El campo oculto `csrfToken` hace falta para entrar.

### `POST /index.php/enf/login/signIn`

Cabeceras:

```
Content-Type: application/x-www-form-urlencoded
Cookie: OJSSID=<valor>
```

Campos:

| Campo | Valor |
|---|---|
| `csrfToken` | el del formulario de entrada |
| `username` | usuario |
| `password` | clave |
| `source` | vacío |
| `remember` | `1` |

Respuestas:

- `302 Found` con `Location: /index.php/enf/submissions`: entró.
- `200 OK` con el formulario: no entró.
- La cookie de sesión dura **30 días** (`Max-Age=2592000`). Al renovarla, el
  servidor manda también `OJSSID=deleted`; hay que quedarse con la última
  cookie válida.

### `GET /index.php/enf/submissions`

Cabecera `Cookie: OJSSID=<valor>`. Devuelve `200` con el panel y el token
`csrfToken` de la sesión. Ese token es el mismo durante toda la sesión y va en
la cabecera `X-Csrf-Token` de las llamadas a la API.

### `GET /index.php/enf/api/v1/submissions`

Cabeceras: `Cookie`, `Accept: application/json`, `X-Csrf-Token`.
Devuelve `200` con `{"itemsMax":n,"items":[...]}`. Cada envío trae `id`,
`dateSubmitted` (`null` si sigue abierto) y `statusLabel`.

### `POST /index.php/enf/api/v1/submissions/{envio}/files`

Cabeceras: `Cookie`, `X-Csrf-Token`, `Accept: application/json` y
`Content-Type: multipart/form-data` con su frontera.

Campos del formulario:

| Campo | Valor |
|---|---|
| `file` | la parte; nombre terminado en `.pdf` y tipo `application/pdf` |
| `fileStage` | `2` (`SUBMISSION_FILE_SUBMISSION`) |
| `genreId` | `1` (género Artículo) |

El `fileStage=1` no vale: OJS responde `403` con
`api.submissionFiles.403.unauthorizedFileStageIdWrite`. El valor correcto es 2.

La página **no comprueba el contenido** del PDF: acepta bytes arbitrarios con
nombre `.pdf` y tipo `application/pdf`, y los devuelve iguales. Se comprobó con
100 KB de bytes aleatorios y el SHA-256 coincidió.

Respuesta `200`:

```json
{
  "id": 41843,
  "fileId": 32331,
  "fileStage": 2,
  "mimetype": "application/pdf",
  "name": {"es_ES": "zdl-part.pdf"},
  "path": "journals/1/articles/7829/....pdf",
  "url": "https://revenfermeria.sld.cu/index.php/enf/$$$call$$$/api/file/file-api/download-file?submissionFileId=41843&submissionId=7829&stageId=1"
}
```

`id` es la referencia para borrar. `url` es el enlace de descarga.

### `GET {url de descarga}`

Cabecera `Cookie: OJSSID=<valor>`. Devuelve `200` con
`Content-Type: application/pdf` y los bytes exactos.

**Sin la cookie no se puede bajar.** Responde `200` con un JSON de error
(`Content-Type: application/json`):

```json
{"status":false,"content":"El rol actual no tiene acceso a esta operación.","elementId":"0","events":null}
```

La API (`GET /api/v1/submissions/{envio}/files/{id}`) responde `403` sin la
cookie. El enlace directo exige la sesión de la cuenta; no hay enlace público
para un archivo de un envío sin publicar.

El método implementa `methods.SessionExporter`: el plan lleva la dirección base
y la cookie `OJSSID` de cada método, y el cliente las usa para bajar cada parte
directo, sin volver a entrar. La cookie viaja cifrada dentro del canal de
control. Si la página la rechaza (`403` o un JSON de error con `200`), el
cliente pide al servidor una sesión nueva (`0x55`), que vuelve a entrar con la
cuenta, y reintenta la parte una vez.

El archivo **no caduca**: vive mientras viva el envío. No hay tiempo de vida.

### `DELETE /index.php/enf/api/v1/submissions/{envio}/files/{id}?stageId=1`

Cabeceras: `Cookie`, `X-Csrf-Token`. El parámetro `stageId=1`
(`WORKFLOW_STAGE_ID_SUBMISSION`) es obligatorio. Sin él, responde `403` con
`user.authorization.roleBasedAccessDenied` y no borra.

- `200` con el archivo borrado: hecho.
- Un segundo borrado da `403` con `user.authorization.submissionFile`, no
  `404`. El método consulta la lista de archivos y lo trata como borrado.
- Borrar un archivo de otro envío o de otra cuenta da `403`.

## Límites medidos

| Prueba | Resultado |
|---|---|
| Parte de 5 MiB | aceptada |
| Parte de 19 MiB | aceptada |
| Parte de 20 970 496 bytes (20 MiB − 1 KiB) | aceptada |
| Parte de 20 971 420 bytes (20 MiB − 100 B) | rechazada |
| Parte de 20 MiB exactos (20 971 520 B) | rechazada |
| Parte de 21 MiB | rechazada |

El corte es `post_max_size = 20M` de PHP. Cuando el cuerpo pasa del límite,
PHP tira el formulario entero y OJS ya no ve `fileStage`; responde `403`:

```json
{"error":"api.submissionFiles.400.noFileStageId","errorMessage":"You must provide a file stage."}
```

No es un mensaje de tamaño, pero es la señal real de que el archivo no cabe.
El método lo traduce a `ErrPageTooLarge`: «la página rechaza el archivo por
tamaño».

`PartLimit()` vale **20 967 424 bytes** (20 MiB − 4 KiB). Deja margen para las
cabeceras del formulario (unos 450 bytes) y para no rozar el corte.

La página anuncia `UPLOAD_MAX_FILESIZE = 20M` en su JavaScript.

Otros límites:

- **Archivos por envío**: no se vio un tope. Se subieron y borraron varias
  partes seguidas.
- **Espacio total de la cuenta**: no se midió el tope. La página tiene un
  mensaje `413 Your user file directory is full` para el directorio de archivos
  públicos, pero ese directorio está desactivado aquí (`/_uploadPublicFile`
  responde `500 api.publicFiles.500.badFilesDir`). No se llenó la cuenta para no
  dejar basura.
- **Subidas por minuto**: no se vio límite. Varias subidas seguidas funcionaron.

## Errores del método

| Caso | Error |
|---|---|
| Faltan usuario o clave | `methods.ErrBadAccount` |
| La página rechaza la cuenta | `revenfermeria: no se pudo entrar; revise el usuario y la clave` |
| La sesión caducó y no se pudo renovar | `revenfermeria: la sesión caducó y no se pudo renovar` |
| La página corta por tamaño | `revenfermeria: la página rechaza el archivo por tamaño` |
| La página no guarda la parte | `revenfermeria: no se pudo subir la parte: <detalle>` |
| La página no entrega la parte | `revenfermeria: no se pudo bajar la parte` |
| La página no borra la parte | `revenfermeria: no se pudo borrar la parte` |
| La cuenta no tiene envío abierto | `revenfermeria: la cuenta no tiene un envío abierto; cree un envío en la revista` |
| Parte mayor que `PartLimit()` | `methods.ErrTooLarge` |

## Sesión

`Login` guarda en `Session.Values` la dirección, el usuario, la clave, el envío,
la cookie y el token CSRF. `Session.ID` lleva el valor de `OJSSID`. Si una
subida, bajada o borrado recibe `401`, `403 api.403.unauthorized` o un `302` al
formulario, el método vuelve a entrar con esos datos y repite la operación una
vez. Así se reutiliza la sesión entre partes y se recupera sola si caduca.

El método implementa `methods.SessionExporter` con la dirección base y la
cookie. El servidor guarda esa sesión al abrir la cuenta y la mete en el plan.

## Pruebas

Las pruebas de red se saltan solas si falta el entorno o no hay internet:

```sh
ZDL_REVENFERMERIA_E2E=1 \
ZDL_REVENFERMERIA_USER=<usuario> \
ZDL_REVENFERMERIA_PASS=<clave> \
go test -run TestE2E -v ./internal/methods/revenfermeria
```

- `TestE2ERoundTrip`: 100 KB como PDF, bajada, SHA-256 igual y borrado (dos
  veces).
- `TestE2EMaxSize`: una parte de `PartLimit()` bytes y borrado.
- `TestE2ETooLarge`: una parte de 20 MiB exactos y el error de la página.

Cada archivo de prueba se borra al terminar.

La prueba de punta a punta del cliente usa el servidor y el cliente de verdad:
sube 5 MB en tres partes de 2 MB, las baja con la cookie del plan, une el
archivo, compara el SHA-256 y comprueba que el envío queda vacío. Otra prueba
mete una cookie caducada en el plan y comprueba que el cliente pide una sesión
nueva y termina bien:

```sh
ZDL_REVENFERMERIA_E2E=1 \
ZDL_REVENFERMERIA_USER=<usuario> \
ZDL_REVENFERMERIA_PASS=<clave> \
go test -run TestE2E -v -count=1 ./internal/client
```
