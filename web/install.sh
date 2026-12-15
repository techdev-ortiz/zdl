#!/bin/sh
# Instalador de zdl para Termux y Linux.
#
#   curl -fsSL https://zdl.techdev.cu/install.sh | sh
#
# Baja el binario de la última versión publicada, comprueba su SHA-256, lo deja
# en el PATH y prueba que corre. No pide contraseña para entrar.
#
# Variables opcionales:
#   ZDL_BASE_URL     sitio de donde bajan los archivos
#   ZDL_INSTALL_DIR  carpeta donde se instala

set -eu

BASE_URL="${ZDL_BASE_URL:-https://github.com/techdev-ortiz/zdl/releases/latest/download}"
NOMBRE="zdl"

rojo() { printf '\033[31m%s\033[0m\n' "$*"; }
verde() { printf '\033[32m%s\033[0m\n' "$*"; }
aviso() { printf '%s\n' "$*"; }
morir() { rojo "error: $*"; exit 1; }

# 1. Herramienta de descarga: curl si está, si no wget.
if command -v curl >/dev/null 2>&1; then
	descargar() { curl -fsSL --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	descargar() { wget -q -O "$2" "$1"; }
else
	morir "hace falta curl o wget para bajar zdl"
fi

# 2. Sistema, arquitectura y entorno.
so="$(uname -s 2>/dev/null || echo desconocido)"
arq="$(uname -m 2>/dev/null || echo desconocido)"

case "$so" in
Linux) ;;
*) morir "este instalador es para Linux y Termux; en Windows usa install.ps1" ;;
esac

# Termux tiene su propio prefijo y su propio bin.
if [ -n "${PREFIX:-}" ] && [ -d "${PREFIX}/bin" ] && [ -d "${PREFIX}/etc" ]; then
	entorno="Termux"
	destino="${ZDL_INSTALL_DIR:-${PREFIX}/bin}"
else
	entorno="Linux"
	if [ -n "${ZDL_INSTALL_DIR:-}" ]; then
		destino="$ZDL_INSTALL_DIR"
	elif [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
		destino="/usr/local/bin"
	elif [ "$(id -u 2>/dev/null || echo 1)" = "0" ]; then
		destino="/usr/local/bin"
	else
		destino="${HOME}/.local/bin"
	fi
fi

case "$arq" in
aarch64 | arm64)
	if [ "$entorno" = "Termux" ]; then
		binario="zdl-termux-arm64"
	else
		binario="zdl-linux-arm64"
	fi
	;;
armv7l | armv7 | armhf) binario="zdl-linux-armv7" ;;
x86_64 | amd64) binario="zdl-linux-amd64" ;;
*) morir "arquitectura no soportada: $arq (hay amd64, arm64, armv7 y termux-arm64)" ;;
esac

aviso "zdl: $entorno $arq"
aviso "destino: $destino"

temporal="$(mktemp -d 2>/dev/null || echo /tmp/zdl-install.$$)"
mkdir -p "$temporal"
trap 'rm -rf "$temporal"' EXIT INT TERM

# 3. Versión publicada. Si no hay archivo VERSION, se sigue sin mostrarla.
if descargar "$BASE_URL/VERSION" "$temporal/VERSION" 2>/dev/null; then
	publicada="$(head -n 1 "$temporal/VERSION" 2>/dev/null | tr -d ' \r\n')"
	[ -n "$publicada" ] && aviso "versión publicada: $publicada"
fi

# 4. Bajar el binario y su SHA-256.
aviso "bajando $binario…"
descargar "$BASE_URL/$binario" "$temporal/$binario" || morir "no se pudo bajar $BASE_URL/$binario"

esperado=""
if descargar "$BASE_URL/SHA256SUMS" "$temporal/SHA256SUMS" 2>/dev/null; then
	esperado="$(awk -v f="$binario" '$2 == f || $2 == "*" f { print $1 }' "$temporal/SHA256SUMS" | head -n 1)"
fi
if [ -z "$esperado" ] && descargar "$BASE_URL/$binario.sha256" "$temporal/$binario.sha256" 2>/dev/null; then
	esperado="$(awk '{ print $1 }' "$temporal/$binario.sha256" | head -n 1)"
fi
[ -n "$esperado" ] || morir "no hay SHA-256 publicado para $binario"

# 5. Comprobar el SHA-256 antes de instalar nada.
if command -v sha256sum >/dev/null 2>&1; then
	real="$(sha256sum "$temporal/$binario" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
	real="$(shasum -a 256 "$temporal/$binario" | awk '{ print $1 }')"
else
	morir "hace falta sha256sum o shasum para comprobar la descarga"
fi

if [ "$esperado" != "$real" ]; then
	morir "el SHA-256 no coincide (esperado $esperado, bajado $real). No se instala nada."
fi
verde "SHA-256 correcto"

# 6. Instalar.
mkdir -p "$destino" 2>/dev/null || morir "no se pudo crear $destino"
cp "$temporal/$binario" "$destino/$NOMBRE" || morir "no se pudo escribir en $destino"
chmod 0755 "$destino/$NOMBRE"

# 7. PATH: avisar si la carpeta no está.
case ":${PATH}:" in
*":$destino:"*) ;;
*)
	aviso ""
	aviso "aviso: $destino no está en tu PATH. Añádelo a tu perfil:"
	aviso "  export PATH=\"$destino:\$PATH\""
	;;
esac

# 8. Probar que corre.
aviso ""
if "$destino/$NOMBRE" --version >/dev/null 2>&1; then
	info="$("$destino/$NOMBRE" --version 2>&1 | head -n 1)"
	verde "instalado: $info"
	aviso "prueba la conexión con: zdl test"
	aviso "si algo falla: zdl doctor"
else
	morir "el binario se copió pero no corre; ejecútalo a mano: $destino/$NOMBRE --version"
fi
