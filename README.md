# zdl

Descargador para Cuba que no gasta datos de más.

El servidor baja el archivo de internet, lo parte y publica las partes en páginas
zero-rated con cuentas propias. El cliente recibe por DNS, en un canal cifrado,
el plan de descarga. Después baja cada parte directo de la página y junta el
archivo. El canal DNS no lleva los bytes del archivo: solo el control.

Esta es la primera tarea del proyecto: la base y el protocolo. Todavía no hay
descargas reales ni páginas. El cliente llega hasta el saludo y dice que no hay
métodos configurados.

## Estado

| Pieza | Estado |
|---|---|
| Estructura, protocolo y cifrado | hecho |
| Mensajes grandes por trozos (hasta 8 MB) | hecho |
| Clave pública del servidor fijada en el cliente | hecho |
| Servidor que arranca, SQLite y licencias | hecho |
| Cliente con `key`, `server`, `test` y `--help` | hecho |
| Métodos con interfaz común y método local de prueba | hecho |
| Panel con login por correo, licencias, métodos, descargas y ajustes | hecho |
| Interfaz de métodos, cuenta y prueba real de velocidad | hecho |
| Descarga real: plan, partes, hash por parte, `-c` y borrado | hecho |
| Instaladores y despliegue | hecho |

## Arquitectura

```
                        canal DNS cifrado (control)
  zdl (cliente)  <------------------------------------>  zdl-server
        |                                                     |
        | baja cada parte directo                             | baja el archivo
        v                                                     v
  páginas zero-rated  <-------------- publica partes ----  internet
```

1. El cliente se conecta al servidor por DNS. Es el canal de control, cifrado.
2. El servidor recibe el enlace, la huella del equipo y la licencia; comprueba
   la licencia en su base de datos. Si no está autorizada, corta ahí.
3. El servidor descarga el archivo, lo parte y sube las partes a páginas
   zero-rated con cuentas propias (los "métodos"), respetando el límite de parte
   de cada método y repartiendo entre el top 5 medido por velocidad.
4. Por el canal cifrado manda al cliente el plan: qué página, qué parte y las
   credenciales de sesión de cada método, también cifradas.
5. El cliente baja cada parte en paralelo, verifica el hash de cada parte, junta
   el archivo y avisa al servidor, que borra las partes.
6. Los métodos se añaden después en el servidor sin actualizar el cliente: cada
   método es un módulo que cumple una interfaz común.

El diseño del protocolo está en [docs/protocol.md](docs/protocol.md).

## Estructura del repositorio

```
cmd/zdl             cliente
cmd/zdl-server      servidor y administración de licencias
cmd/zdl-fileserver  servidor de archivos de prueba
internal/protocol   mensajes del canal de control
internal/crypto     X25519, XChaCha20-Poly1305, sesiones
internal/transport  interfaz de transporte, memoria y DNS sobre TXT
internal/server     servidor, configuración, panel y licencias
internal/client     cliente, configuración, huella e interfaz de terminal
internal/methods    interfaz de método y método local de prueba
internal/store      SQLite: licencias, dispositivos, métodos, trabajos, partes, eventos
internal/version    versión compartida
web                 panel e instaladores
.github             flujo de publicación
Makefile            compilación y publicación
compose.yaml        servidor para el VPS
DEPLOY.md           paso a paso del despliegue
docs                documentación del protocolo y de los métodos
```

## Compilar

Necesitas Go 1.26 o más nuevo.

La clave pública del servidor no está en el código: entra al compilar con
`ZDL_SERVER_PUBKEY`. Sin ella el `Makefile` se detiene y avisa.

```sh
make build ZDL_SERVER_PUBKEY=<hex>     # binario del equipo actual
make server                            # zdl-server
make dist ZDL_SERVER_PUBKEY=<hex>      # los cinco binarios en dist/ + SHA-256 de cada uno
```

`make dist` deja, sin CGO y con la clave fija dentro:

| Archivo | Para qué |
|---|---|
| `dist/zdl-linux-amd64` | Linux de 64 bits |
| `dist/zdl-linux-arm64` | Linux ARM64 |
| `dist/zdl-linux-armv7` | Linux ARM de 32 bits (ARMv7) |
| `dist/zdl-windows-amd64.exe` | Windows de 64 bits |
| `dist/zdl-termux-arm64` | Termux en ARM64 |

Junto a cada binario queda `<archivo>.sha256`, y `dist/SHA256SUMS` con todas las
sumas. `dist/VERSION` lleva la versión publicada. Los instaladores bajan esa
versión y no instalan nada si el SHA-256 no coincide.

La versión sale de la etiqueta de git (`git describe`), o de `VERSION=` si la
pasas. `zdl --version` muestra la versión y la huella de la clave del servidor.

A mano:

```sh
go build -ldflags "-X github.com/techdev-ortiz/zdl/internal/client.PinnedServerKeyHex=<hex>" -o zdl ./cmd/zdl
go build -o zdl-server ./cmd/zdl-server
```

## Instalar

```sh
# Termux y Linux
curl -fsSL https://zdl.techdev.cu/install.sh | sh
```

```powershell
# Windows
powershell -ExecutionPolicy ByPass -c "irm https://zdl.techdev.cu/install.ps1 | iex"
```

Los dos bajan el binario de la última versión, comprueban su SHA-256, lo dejan
en el PATH y prueban que corre. `install.sh` usa `wget` si falta `curl`, y sin
permisos instala en `~/.local/bin`; `install.ps1` instala en
`%LOCALAPPDATA%\zdl` y no pide administrador. Los archivos están en
`web/install.sh` y `web/install.ps1`, y el panel los sirve.

## Publicar una versión

Al subir una etiqueta `v*`, el flujo de `.github/workflows/release.yml` compila
los cinco binarios con `make dist`, calcula el SHA-256 de cada uno y crea la
versión con los binarios, `SHA256SUMS`, `VERSION` y los archivos `.sha256`. La
clave fija sale del secreto `ZDL_SERVER_PUBKEY` del repositorio.

```sh
git tag v0.2.3
git push origin v0.2.3
```

## Desplegar

El servidor va en el VPS con Docker: `compose.yaml`, `.env` y un volumen para la
base y las claves. El paso a paso, con comprobaciones, está en
[DEPLOY.md](DEPLOY.md).

## Correr el servidor en local

1. Copia la configuración de ejemplo:

   ```sh
   cp .env.example .env
   ```

2. Arranca el servidor en el puerto local del canal DNS:

   ```sh
   ./zdl-server
   ```

   El servidor crea `zdl.db` y `zdl-key.txt` si no existen, y muestra su clave
   pública y cuántos métodos tiene.

3. Crea una licencia:

   ```sh
   ./zdl-server license new --name "mi equipo"
   ```

   Imprime la clave, por ejemplo `ZDL-7K2M-...`. También puedes ver
   `./zdl-server license list` y revocar con
   `./zdl-server license revoke <clave>`.

## Correr el cliente en local

El servidor escucha en `127.0.0.1:5353`, no en el puerto 53. Para las pruebas
locales el cliente acepta una dirección DNS propia:

```sh
export ZDL_RESOLVER=127.0.0.1:5353

./zdl server 127.0.0.1       # el dominio lo pone el resolver; para DNS real usa el tuyo
./zdl key ZDL-XXXX-XXXX-XXXX-XXXX
./zdl test
```

Con `ZDL_RESOLVER` el cliente habla con ese servidor y usa el dominio configurado
como sufijo del nombre DNS. En producción no hace falta: el dominio por defecto
es `dns.techdev.cu` y se resuelve con el DNS del sistema.

Sin servidor de páginas, `zdl test` muestra el saludo, la licencia autorizada y
que hay 0 métodos configurados. `zdl <enlace>` termina con código 4.

## Comandos del cliente

```
zdl <enlace> [opciones]     descarga un archivo
zdl key <clave>             guarda la licencia
zdl key                     muestra la licencia guardada
zdl server <dominio>        cambia el servidor
zdl server                  muestra el servidor
zdl test                    prueba la conexión con el servidor
zdl doctor                  diagnóstico: versión, configuración y canal
zdl update                  busca una versión nueva
zdl --version               muestra la versión
zdl --help                  muestra la ayuda
```

Opciones de descarga:

```
-o, --output <archivo>      nombre del archivo de salida
-c, --continue              continúa una descarga empezada
-p, --parts <n>             número de partes en paralelo (1 a 64)
-q, --silence               sin animación ni barra
-v, --verbose               más detalle
    --test                  prueba el plan sin bajar el archivo
```

Códigos de salida:

| Código | Significado |
|---|---|
| 0 | bien |
| 1 | error general |
| 2 | licencia no autorizada |
| 3 | sin respuesta DNS |
| 4 | ningún método responde |
| 5 | archivo dañado |

## Configuración

- Linux y Termux: `~/.config/zdl/config.json`
- Windows: `%APPDATA%\zdl\config.json`
- Permiso 600.

Guardan la licencia, el servidor (por defecto `dns.techdev.cu`), la huella del
equipo y, si hace falta, una dirección DNS para pruebas.

La huella sale de datos estables del equipo, sin permisos de administrador:
`/etc/machine-id`, el identificador de la plataforma (en Windows, `MachineGuid`
del registro) y el nombre del equipo. Se guarda como 32 caracteres
hexadecimales.

Variables de entorno útiles:

| Variable | Efecto |
|---|---|
| `ZDL_CONFIG_FILE` | ruta exacta del archivo de configuración |
| `ZDL_RESOLVER` | dirección DNS a usar (por ejemplo `127.0.0.1:5353`) |
| `NO_COLOR` | quita el color de la animación |

## Comandos del servidor

```
zdl-server                             arranca el servidor
zdl-server license new --name "..."    crea una licencia e imprime la clave
zdl-server license list                lista las licencias
zdl-server license revoke <clave>      revoca una licencia
zdl-server keys generate               crea el par de claves fijo e imprime la clave pública
zdl-server keys show                   imprime la clave pública y su huella
zdl-server version                     muestra la versión
zdl-fileserver                         servidor de archivos de prueba (local)
```

## Una descarga, paso a paso

1. `zdl <enlace>` abre el canal cifrado y comprueba la licencia.
2. El servidor baja el archivo de internet y lo parte (2 MB por defecto).
3. Prueba los métodos en pie, se queda con el top 5 por velocidad medida y
   reparte las partes según el peso y el límite de cada cuenta.
4. Publica cada parte en una página y manda el plan cifrado al cliente.
5. El cliente baja cada parte directo de la página, en paralelo, y comprueba
   su SHA-256. Si una parte falla, el servidor la publica otra vez en otro
   método y el cliente sigue por ahí sin perder lo bajado.
6. El cliente junta el archivo, comprueba el hash completo y avisa. El servidor
   borra las partes de las páginas.

Opciones: `-p` partes en paralelo, `-o` archivo de salida, `-q` silencio,
`-v` detalle por parte y método, `-c` continuar tras un corte.

## Métodos nuevos

Para añadir un método se escribe un paquete que cumpla `methods.Method`, se
registra en el servidor y se crea la cuenta desde el panel. El cliente no
cambia. La guía completa está en `docs/methods/README.md` y el esqueleto para
copiar en `docs/methods/PLANTILLA.md`.

Prueba en local con el método de referencia:

```sh
./zdl-fileserver -addr 127.0.0.1:9100 -usuario ana -clave clave
# Panel → Métodos → httpfile → Añadir cuenta con http://127.0.0.1:9100
```

## Clave pública fijada

El cliente no confía en la clave que le entrega el servidor: lleva grabada la
clave de producción y la exige. Si no coincide, corta con un mensaje claro.
Así un atacante no puede falsificar la respuesta DNS y ponerse en medio.

1. En el servidor, `zdl-server keys generate` crea el par y muestra la clave
   pública y su huella.
2. Esa clave se graba en el cliente al compilar, desde `ZDL_SERVER_PUBKEY`:

   ```sh
   make build ZDL_SERVER_PUBKEY=<hex>
   ```

3. `zdl test` muestra la huella del servidor para compararla con
   `zdl-server keys show`.

Para desarrollo y pruebas hay un escape: `ZDL_ALLOW_SERVER_KEY=<hex>` acepta
la clave de un servidor local. En producción no se define.

Variables de entorno (o archivo `.env`):

| Variable | Por defecto |
|---|---|
| `ZDL_DNS_ADDR` | `127.0.0.1:5353` |
| `ZDL_DOMAIN` | `dns.techdev.cu` |
| `ZDL_DB_PATH` | `zdl.db` |
| `ZDL_KEY_PATH` | `zdl-key.txt` |
| `ZDL_WEB_DIR` | `web` |
| `ZDL_HTTP_ADDR` | `127.0.0.1:8080` |
| `ZDL_PANEL_EMAIL` | `alejandro.techdev@proton.me` |
| `ZDL_SMTP_HOST` | `live.smtp.mailtrap.io` |
| `ZDL_SMTP_PORT` | `587` |
| `ZDL_SMTP_USER` | `api` |
| `ZDL_SMTP_PASS` | vacío (secreto, solo en el servidor) |
| `ZDL_SMTP_FROM` | `control@techdev.cu` |
| `ZDL_ENABLE_LOCAL_METHOD` | `0` |

Sin `ZDL_SMTP_PASS` el servidor no manda correos: escribe el código de acceso en
su registro. Sirve para probar en local. En el servidor va la clave real.

## Licencias

- Una licencia vale para un solo equipo.
- No caduca.
- Se revoca desde el panel o desde la terminal.
- Si la licencia no está autorizada, el servidor corta en el saludo. La
  restricción vive solo en el servidor; el cliente no puede saltarla.
- Sin límite de descargas mientras la licencia esté autorizada.

## Panel

El panel lo sirve el mismo `zdl-server` en `ZDL_HTTP_ADDR`, detrás del proxy del
VPS. Todo va en una sola página, sin recargas, y los datos se refrescan solos
cada pocos segundos.

Entrada: se escribe el correo permitido, llega un código de seis números y se
pega. El código sirve una vez, caduca a los 10 minutos y admite 5 intentos. Hay
como mucho 3 envíos por minuto. La sesión queda en una cookie larga hasta que se
sale.

Vistas:

- **Resumen**: licencias activas, métodos en verde y en rojo, descargas de hoy,
  tráfico total y versión de cliente más usada.
- **Licencias**: lista con nombre, huella, estado, último uso y descargas;
  crear, renombrar, revocar y reactivar; detalle con historial, métodos usados,
  direcciones de las consultas y botón de revocar al instante.
- **Métodos**: estado, latencia, velocidad medida, tamaño de parte, peso y
  cuentas; activar, desactivar y probar ahora; detalle con gráfica de uso y
  fallos. Mientras no haya métodos reales muestra datos de prueba.
- **Descargas** y **Registro**: trabajos y eventos (ingresos, rechazos, caídas,
  errores).
- **Ajustes**: correo permitido, tamaño de parte, métodos en el top, tiempo de
  espera y versión mínima del cliente.

Todo `/api/*` exige sesión. Sin cookie no se devuelve ningún dato.

Para probar el panel en local:

```sh
./zdl-server          # escribe el código de acceso en el registro
# abre http://127.0.0.1:8080
```

## Pruebas

```sh
go test ./...
```

Las pruebas cubren:

- ida y vuelta de cada mensaje del protocolo;
- rechazo de mensaje manipulado, repetido o truncado;
- apertura de sesión y claves derivadas en ambos lados;
- mensajes de 4 KB y 200 KB por trozos, con trozos desordenados, repetidos y
  perdidos, y sin bloquearse si el servidor no responde;
- clave pública fijada: acepta la correcta y rechaza otra;
- transporte en memoria y transporte DNS sobre TXT en local;
- esquema SQLite y las seis tablas;
- panel: sesión obligatoria, código de un solo uso, caducidad, límite de envíos,
  bloqueo tras 5 intentos, licencias, cuentas de métodos, descargas, registro y
  ajustes;
- descarga completa de 20 MB con dos métodos, partes perdidas y repetidas,
  método que cae a mitad, reanudar tras un corte, hash roto, caducidad y
  cancelación;
- licencia autorizada, revocada, desconocida y atada a otro equipo;
- configuración con permiso 600 y huella estable;
- rótulo y barra de progreso de 25 a 64 columnas;
- método local de prueba y su registro;
- instaladores servidos por el panel, sin sesión y sin secretos;
- `zdl doctor` con un canal de mentiras: responde, no responde, otra clave,
  clave corta, sin clave fija y tiempo de espera;
- instalador de Linux y Termux con SHA-256 bueno, malo, por archivo y sin suma.

## Siguiente parte

La siguiente tarea son los métodos reales: el adaptador con cuentas, la prueba de
métodos y el top 5 por velocidad, la subida de partes, el plan al cliente, la
bajada en paralelo con hash por parte y el borrado de partes.
