# Despliegue de zdl en el VPS

Esta guía es para ti, en el servidor. Cada paso dice qué hacer y cómo
comprobar que quedó bien. Nada de esto lo hace el programa solo.

El reparto del puerto 53 y el proxy los montas tú. Aquí solo se pone
`zdl-server` a funcionar detrás de ellos.

---

## 0. Antes de empezar

Necesitas:

- Un VPS con Linux y Docker con `docker compose`.
- El dominio `zdl.techdev.cu` apuntando al VPS.
- La clave del SMTP de Mailtrap.
- Una copia de este repositorio en el VPS.

Comprobación:

```sh
docker --version && docker compose version
```

---

## 1. Traer el código

```sh
cd /opt
sudo git clone https://github.com/techdev-ortiz/zdl.git
cd zdl
```

Comprobación:

```sh
git log --oneline -1
```

Debe salir el último commit de `main`.

---

## 2. Crear el `.env`

```sh
cd /opt/zdl
cp .env.example .env
nano .env
```

Rellena estos valores:

| Variable | Qué poner |
|---|---|
| `ZDL_PANEL_EMAIL` | tu correo: recibe el código de acceso |
| `ZDL_SMTP_HOST` | `live.smtp.mailtrap.io` |
| `ZDL_SMTP_PORT` | `587` |
| `ZDL_SMTP_USER` | `api` |
| `ZDL_SMTP_PASS` | la clave de Mailtrap |
| `ZDL_SMTP_FROM` | `control@techdev.cu` |
| `ZDL_DOMAIN` | `dns.techdev.cu` |
| `ZDL_ENABLE_LOCAL_METHOD` | `0` |

No cambies las rutas: `ZDL_DB_PATH=/datos/zdl.db` y
`ZDL_KEY_PATH=/datos/zdl-key.txt` son las del volumen.

Protege el archivo:

```sh
chmod 600 .env
```

Comprobación:

```sh
grep -c '^ZDL_' .env
```

Debe salir un número mayor que 8. Y:

```sh
grep '^ZDL_SMTP_PASS=.\+' .env >/dev/null && echo "clave puesta" || echo "FALTA la clave"
```

---

## 3. Crear la carpeta de datos

```sh
cd /opt/zdl
mkdir -p datos
sudo chown -R 10001:10001 datos
```

El contenedor corre con el usuario 10001. Si la carpeta es de otro dueño, la
base no se puede escribir.

Comprobación:

```sh
ls -ld datos
```

Debe decir `10001 10001`.

---

## 4. Levantar el servidor

```sh
cd /opt/zdl
docker compose up -d --build
```

Comprobación 1, los servicios:

```sh
docker compose ps
```

Debe salir `zdl-server` en estado `running`.

Comprobación 2, el registro:

```sh
docker compose logs --tail 30
```

Debe mostrar la versión, el canal DNS, la huella de la clave y el panel.

Comprobación 3, el panel responde:

```sh
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:4100/
```

Debe salir `200`.

Comprobación 4, los instaladores:

```sh
curl -sS http://127.0.0.1:4100/install.sh | head -3
curl -sS http://127.0.0.1:4100/install.ps1 | head -3
```

Debe salir el principio de cada script.

---

## 5. Sacar la clave pública

```sh
docker compose exec zdl-server zdl-server keys show
```

Sale la clave pública en hexadecimal y la huella en cuatro grupos.

Comprobación: guarda esos dos valores. La huella debe coincidir con la que
muestra el registro del paso 4.

Si el archivo de la clave ya existía, el comando no lo pisa. Para crearlo desde
cero:

```sh
docker compose exec zdl-server zdl-server keys generate
```

Solo se hace una vez. Si lo repites, avisa de que ya existe y no cambia nada.

---

## 6. Guardar la clave en el repositorio

En GitHub: **Settings → Secrets and variables → Actions → New repository
secret**.

- Nombre: `ZDL_SERVER_PUBKEY`
- Valor: la clave pública del paso 5, en hexadecimal.

Esta clave es la que se graba en los binarios al publicar. Nunca va en el
código.

Comprobación: el secreto aparece en la lista. No se puede volver a leer, solo
reemplazar.

---

## 7. Publicar una versión

En tu equipo, con el repositorio clonado:

```sh
git tag v0.2.0
git push origin v0.2.0
```

El flujo de GitHub Actions compila los tres binarios, calcula el SHA-256 y crea
la versión con los archivos.

Comprobación:

```sh
gh release view v0.2.0
```

Debe listar `zdl-linux-amd64`, `zdl-linux-arm64`, `zdl-linux-armv7`,
`zdl-windows-amd64.exe`, `zdl-termux-arm64`, `SHA256SUMS`, `VERSION` y un
`.sha256` por binario.

Si el flujo falla por falta de clave, el secreto del paso 6 no está puesto.

---

## 8. Servir los instaladores y el panel

El servidor ya sirve el panel y los instaladores en `127.0.0.1:4100`. El proxy
tiene que publicar estas rutas en `https://zdl.techdev.cu`:

| Ruta | Destino |
|---|---|
| `/install.sh` | `http://127.0.0.1:4100/install.sh` |
| `/install.ps1` | `http://127.0.0.1:4100/install.ps1` |
| `/` y `/api/*` | `http://127.0.0.1:4100` |

Con Nginx:

```nginx
server {
    server_name zdl.techdev.cu;

    location / {
        proxy_pass http://127.0.0.1:4100;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }

    listen 443 ssl;
    # ... certificados ...
}

server {
    listen 80;
    server_name zdl.techdev.cu;
    return 301 https://$host$request_uri;
}
```

Comprobación desde fuera:

```sh
curl -sS https://zdl.techdev.cu/install.sh | head -3
curl -sS -o /dev/null -w '%{http_code}\n' https://zdl.techdev.cu/
```

Debe salir el script y `200`.

---

## 9. Reparto del DNS y del puerto 53

El control de zdl escucha en UDP 5353 dentro del VPS. El puerto 53 lo ocupa tu
DNS. El reparto lo montas tú: las consultas cuyo nombre empieza por `_zdl.` y
llevan el dominio `ZDL_DOMAIN` van a `127.0.0.1:5353`; el resto sigue en tu DNS.

Comprobación, desde el VPS:

```sh
dig +short _zdl.dns.techdev.cu TXT @127.0.0.1
```

Debe contestar algo, no un error.

Comprobación desde fuera, con el cliente:

```sh
zdl test
```

Debe mostrar la huella esperada, la licencia autorizada y el número de métodos.

---

## 10. Crear la primera licencia

```sh
docker compose exec zdl-server zdl-server license new --name "mi equipo"
```

Imprime la clave, con la forma `ZDL-XXXX-XXXX-XXXX-XXXX`. Guárdala.

Comprobación:

```sh
docker compose exec zdl-server zdl-server license list
```

Debe aparecer tu licencia.

En el equipo del cliente:

```sh
zdl key ZDL-XXXX-XXXX-XXXX-XXXX
zdl test
```

Debe decir «autorizada».

---

## 11. Entrar al panel

Abre `https://zdl.techdev.cu` en el navegador. Escribe el correo de
`ZDL_PANEL_EMAIL`. Llega un código de seis números a ese correo. Pégalo.

Comprobación: entras y ves el resumen. Si no llega el correo, mira
`docker compose logs --tail 50`: sin clave SMTP el código sale en el registro.

---

## 12. Añadir una cuenta de método

En el panel, **Métodos → Añadir cuenta**. Rellena los campos que pide el método
y guarda. El panel prueba la cuenta de verdad: sube una muestra, la baja y la
borra.

Comprobación: la cuenta queda en verde, con latencia y velocidad medidas. Pulsa
«Probar ahora» otra vez y mira la gráfica de uso.

La sesión de cada método viaja al cliente dentro del plan cifrado, junto con la
clave y las URL de las partes. El cliente baja con esa sesión y la renueva por el
canal de control si caduca. No hay nada que configurar: sale de la cuenta que
acabas de guardar.

Si una cuenta deja de abrir sesión a mitad de una descarga, el plan la marca
caída, esas partes se publican con otro método y el evento `metodo_caido` queda
en el Registro del panel. Para verlo:

```sh
docker compose exec zdl-server zdl-server license list
```

Y en el panel, **Registro**, busca `metodo_caido`.

---

## 13. Copia de seguridad

La base y las claves están en `/opt/zdl/datos`.

```sh
mkdir -p /root/copias
docker compose exec zdl-server sh -c 'tar -C /datos -cf - .' | gzip > /root/copias/zdl-$(date +%F).tar.gz
```

Comprobación:

```sh
tar -tzf /root/copias/zdl-$(date +%F).tar.gz
```

Debe listar `zdl.db` y `zdl-key.txt`.

Guarda una copia de la clave en un sitio aparte: sin ella no puedes compilar un
cliente que hable con este servidor.

---

## 14. Actualizar una versión nueva

```sh
cd /opt/zdl
sudo git pull
docker compose up -d --build
```

La base y las claves no se tocan: están en el volumen.

Comprobación:

```sh
docker compose logs --tail 20
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:4100/
```

---

## Problemas comunes

| Síntoma | Qué mirar |
|---|---|
| El panel no abre | `docker compose ps` y `docker compose logs` |
| No llega el código | `ZDL_SMTP_PASS` vacío: el código sale en el registro |
| `zdl test` dice «sin respuesta DNS» | el reparto del 53 no llega a UDP 5353 |
| `zdl test` dice «clave pública no es la esperada» | la clave del binario es otra: vuelve a publicar con el secreto |
| «licencia no autorizada» | la clave está mal, revocada o atada a otro equipo |
| «ningún método responde» | no hay cuentas en verde en Métodos, o todas dejaron de abrir sesión |
| En el equipo del cliente algo falla | `zdl doctor`: dice versión, ruta de `config.json`, licencia, huella, si el DNS de control responde y si la clave del servidor coincide |
| El Registro dice `metodo_caido` | la cuenta del método no entra: revisa usuario y clave en Métodos |
| La base no se abre | el dueño de `datos` no es 10001 |
