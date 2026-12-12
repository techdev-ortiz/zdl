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
| Servidor que arranca, SQLite y licencias | hecho |
| Cliente con `key`, `server`, `test` y `--help` | hecho |
| Métodos con interfaz común y método local de prueba | hecho |
| Descarga real y páginas | pendiente |
| Panel con datos reales y login por correo | pendiente |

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
internal/protocol   mensajes del canal de control
internal/crypto     X25519, XChaCha20-Poly1305, sesiones
internal/transport  interfaz de transporte, memoria y DNS sobre TXT
internal/server     servidor, configuración y licencias
internal/client     cliente, configuración, huella e interfaz de terminal
internal/methods    interfaz de método y método local de prueba
internal/store      SQLite: licencias, dispositivos, métodos, trabajos, partes, eventos
internal/version    versión compartida
web                 panel (esqueleto)
docs                documentación del protocolo
```

## Compilar

Necesitas Go 1.26 o más nuevo.

```sh
go build -o zdl ./cmd/zdl
go build -o zdl-server ./cmd/zdl-server
```

En Termux:

```sh
pkg install golang
go build -o zdl ./cmd/zdl
```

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
zdl-server version                     muestra la versión
```

Variables de entorno (o archivo `.env`):

| Variable | Por defecto |
|---|---|
| `ZDL_DNS_ADDR` | `127.0.0.1:5353` |
| `ZDL_DOMAIN` | `dns.techdev.cu` |
| `ZDL_DB_PATH` | `zdl.db` |
| `ZDL_KEY_PATH` | `zdl-key.txt` |
| `ZDL_WEB_DIR` | `web` |
| `ZDL_ENABLE_LOCAL_METHOD` | `0` |

## Licencias

- Una licencia vale para un solo equipo.
- No caduca.
- Se revoca desde el panel o desde la terminal.
- Si la licencia no está autorizada, el servidor corta en el saludo. La
  restricción vive solo en el servidor; el cliente no puede saltarla.
- Sin límite de descargas mientras la licencia esté autorizada.

## Pruebas

```sh
go test ./...
```

Las pruebas cubren:

- ida y vuelta de cada mensaje del protocolo;
- rechazo de mensaje manipulado, repetido o truncado;
- apertura de sesión y claves derivadas en ambos lados;
- transporte en memoria y transporte DNS sobre TXT en local;
- esquema SQLite y las seis tablas;
- licencia autorizada, revocada, desconocida y atada a otro equipo;
- configuración con permiso 600 y huella estable;
- rótulo y barra de progreso de 25 a 64 columnas;
- método local de prueba y su registro.

## Siguiente parte

La siguiente tarea es licencias y panel: crear y revocar licencias desde una
página, login por código al correo y las vistas Resumen, Licencias, Métodos,
Descargas, Registro y Ajustes. Después vienen los métodos reales, la descarga con
partes y el despliegue.
