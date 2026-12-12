# Cómo añadir un método

Un método publica **partes** de un archivo en una página y devuelve un enlace
público para que el cliente las baje directo. El servidor baja el archivo de
internet, lo parte y reparte las partes entre los métodos en pie. El cliente
baja cada parte sola, comprueba su hash y arma el archivo.

Para añadir un método no se toca el cliente. Solo hacen falta tres cosas:

1. Un paquete nuevo que cumpla la interfaz `methods.Method`.
2. Registrarlo en `internal/server/server.go`.
3. Crear la cuenta desde el panel (los campos del formulario salen del propio
   método).

## El contrato

Archivo: `internal/methods/method.go`.

```go
type Method interface {
	Name() string
	Description() string
	Fields() []Field
	PartLimit() int64
	MultiPart() bool
	Login(ctx context.Context, account Account) (*Session, error)
	Check(ctx context.Context, session *Session) error
	Upload(ctx context.Context, session *Session, name string, size int64, data io.Reader) (Upload, error)
	Download(ctx context.Context, session *Session, up Upload, w io.Writer) error
	Delete(ctx context.Context, session *Session, up Upload) error
	Probe(ctx context.Context, session *Session) (Probe, error)
}
```

Qué hace cada cosa:

| Método | Para qué sirve |
|---|---|
| `Name` | Nombre corto y estable. Es la clave del registro y de la base. |
| `Description` | Una frase para el panel. |
| `Fields` | Datos de la cuenta. El panel pinta el formulario solo. |
| `PartLimit` | Tamaño máximo de parte que aguanta la página, en bytes. |
| `MultiPart` | `true` si sube varias partes en una sola petición. |
| `Login` | Abre sesión con los datos de la cuenta y devuelve algo reutilizable. |
| `Check` | Dice si la sesión sigue viva. |
| `Upload` | Publica una parte y devuelve `Ref` (para borrar) y `URL` (para bajar). |
| `Download` | Baja una parte ya publicada. Se usa en la prueba del método. |
| `Delete` | Borra una parte. **Debe poder llamarse dos veces sin error.** |
| `Probe` | Prueba corta real: sube una muestra, la baja, comprueba el hash y la borra. Devuelve latencia y velocidad. |

### La cuenta

`Fields` declara los datos. Cada campo tiene:

```go
methods.Field{
	Key:      "url",          // nombre del dato
	Label:    "Dirección",    // texto del formulario
	Kind:     "url",          // "texto", "clave" o "url"
	Help:     "Por ejemplo https://mi-pagina", // ayuda corta
	Required: true,           // el panel exige el dato
	Secret:   true,           // no se muestra después de guardarlo
}
```

La cuenta llega a `Login` como `methods.Account`, un mapa `clave → valor`.
El panel guarda la cuenta en la base y la prueba al guardarla.

### La sesión

`Login` devuelve `*methods.Session`. `Session.ID` debe llevar lo que haga falta
para hablar con la página (un token, una cookie, un nombre de usuario).
`Session.Values` sirve para recordar la dirección base u otros datos.
La sesión se puede reutilizar: no hace falta volver a entrar por cada parte.

Si la página exige sesión para bajar las partes, el método implementa además
`methods.SessionExporter`:

```go
func (m *Method) ExportSession(s *methods.Session) (base, cookie string, ok bool)
```

El servidor pone `base` y `cookie` en el plan, y el cliente las usa para bajar
cada parte sin volver a entrar. La cookie viaja cifrada dentro del canal de
control. Si la página la rechaza, el cliente pide otra sesión al servidor.

### La prueba de velocidad

`methods.DefaultProbe` ya hace todo el trabajo: sube 256 KB, los baja, compara
el SHA-256, borra y mide latencia y velocidad. Un método nuevo solo tiene que
llamarlo desde `Probe`:

```go
func (m *Method) Probe(ctx context.Context, s *methods.Session) (methods.Probe, error) {
	return methods.DefaultProbe(ctx, m, s)
}
```

El servidor usa la velocidad medida para ordenar los métodos. El top 5
configurable en Ajustes, y el reparto de partes respeta el peso de cada cuenta
y su límite de parte.

## Ejemplo completo: un método nuevo

El método de referencia está en `internal/methods/httpfile`. Habla con un
servidor HTTP de archivos que tiene:

- `POST /sesion` → `{"token": "..."}`
- `GET /sesion` → 200 si el token vale
- `POST /archivo?nombre=...` → `{"ref": "...", "url": "..."}`
- `GET /descarga/{ref}` → los bytes
- `DELETE /archivo/{ref}` → 204

Su configuración son tres campos: dirección, usuario y clave. Su límite de
parte es 2 MB y sube una parte por petición.

Para probarlo en local:

```sh
go run ./cmd/zdl-fileserver -addr 127.0.0.1:9100 -usuario ana -clave clave
```

Después, en el panel, Métodos → `httpfile` → Añadir cuenta, y se pone
`http://127.0.0.1:9100`, `ana`, `clave`. Al guardar, el panel sube una muestra,
la baja, la borra y dice si la cuenta sirve.

## Cómo se registra

En `internal/server/server.go`, dentro de `New`:

```go
if err := registry.Register(func() methods.Method { return miMetodo.New() }); err != nil {
	return nil, err
}
```

El registro llama a `Name()` y guarda una fábrica. El panel ve el método sin
tocar nada más: aparece en `/api/metodos/tipos` y se puede crear su cuenta.
No hay que recompilar el cliente.

## Borrado

- Al terminar una descarga, el servidor llama a `Delete` por cada parte.
- Si un trabajo caduca (24 h sin actividad), también.
- Si se cancela desde el panel o con `zdl`, también.
- `Delete` debe tolerar que la parte ya no esté: devolver `nil` es lo correcto.

Si el borrado falla, el servidor lo anota en el registro y sigue. La parte
queda en la página y la borra el sistema de la página, no zdl.

## Qué NO debe hacer un método

- **No** guardar datos del archivo en el servidor de zdl. Las partes van a la
  página; zdl solo guarda el enlace.
- **No** devolver una `URL` que necesite cookies o cabeceras para bajar, salvo
  que el método implemente `SessionExporter`. En ese caso el plan lleva la
  cookie y el cliente la usa en un GET simple; sin `SessionExporter`, el método
  no sirve para el plan.
- **No** devolver una `Ref` que no permita borrar la parte.
- **No** subir partes mayores que `PartLimit`.
- **No** inventar la velocidad: la medida sale de la prueba real.
- **No** bloquear sin límite: todas las llamadas reciben `ctx` y deben
  respetarlo.
- **No** imprimir por pantalla.
- **No** pedir datos que no estén en `Fields`.

## Pruebas de un método nuevo

1. Prueba unitaria con el servidor de prueba
   (`internal/methods/httpfile/testserver`): login, subida, descarga, borrado y
   la muestra de `Probe`.
2. Revisa que borrar dos veces no falla.
3. Revisa que una parte mayor que el límite devuelve `methods.ErrTooLarge`.
4. Arranca `zdl-fileserver`, crea la cuenta desde el panel y pulsa
   «Probar ahora».
5. Descarga un archivo real con `zdl` y mira la vista Descargas del panel.
