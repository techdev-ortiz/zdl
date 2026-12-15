# Instalador de zdl para Windows.
#
#   powershell -ExecutionPolicy ByPass -c "irm https://zdl.techdev.cu/install.ps1 | iex"
#
# Baja el binario de la última versión publicada, comprueba su SHA-256, lo deja
# en %LOCALAPPDATA%\zdl y añade esa carpeta al PATH del usuario. No pide permisos
# de administrador.
#
# Parámetros opcionales:
#   -BaseUrl     sitio de donde bajan los archivos
#   -InstallDir  carpeta donde se instala

[CmdletBinding()]
param(
    [string]$BaseUrl = "https://github.com/techdev-ortiz/zdl/releases/latest/download",
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "zdl")
)

$ErrorActionPreference = "Stop"
$binario = "zdl-windows-amd64.exe"

function Morir($mensaje) {
    Write-Host "error: $mensaje" -ForegroundColor Red
    exit 1
}

# 1. Arquitectura.
$arq = $env:PROCESSOR_ARCHITECTURE
if ($arq -ne "AMD64" -and $arq -ne "ARM64") {
    Morir "este instalador es para Windows 64 bits; se detectó $arq"
}
if ($arq -eq "ARM64") {
    Write-Host "aviso: Windows ARM64 usará el binario amd64 (funciona con emulación)" -ForegroundColor Yellow
}

Write-Host "zdl: Windows $arq"
Write-Host "destino: $InstallDir"

# 2. Bajar el binario, la versión y las sumas.
$temporal = Join-Path $env:TEMP ("zdl-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $temporal -Force | Out-Null

try {
    $destinoBin = Join-Path $temporal $binario
    Write-Host "bajando $binario..."
    try {
        $publicada = $null
        try {
            $publicada = (Invoke-WebRequest -Uri "$BaseUrl/VERSION" -UseBasicParsing).Content
            if ($publicada) { Write-Host "versión publicada: $($publicada.ToString().Trim())" }
        } catch {
            $publicada = $null
        }
        Invoke-WebRequest -Uri "$BaseUrl/$binario" -OutFile $destinoBin -UseBasicParsing
        $sumas = Join-Path $temporal "SHA256SUMS"
        try {
            Invoke-WebRequest -Uri "$BaseUrl/SHA256SUMS" -OutFile $sumas -UseBasicParsing
        } catch {
            Invoke-WebRequest -Uri "$BaseUrl/$binario.sha256" -OutFile $sumas -UseBasicParsing
        }
    } catch {
        Morir "no se pudo bajar de $BaseUrl ($($_.Exception.Message))"
    }

    # 3. Comprobar el SHA-256 antes de instalar nada.
    $linea = Select-String -Path $sumas -Pattern ([regex]::Escape($binario)) | Select-Object -First 1
    if ($linea) {
        $esperado = ($linea.Line -split '\s+')[0]
    } else {
        $esperado = (Get-Content -Path $sumas -TotalCount 1).Trim().Split(' ')[0]
    }
    if (-not $esperado) { Morir "no hay SHA-256 publicado para $binario" }

    $esperado = $esperado.ToLower()
    $real = (Get-FileHash -Path $destinoBin -Algorithm SHA256).Hash.ToLower()
    if ($esperado -ne $real) {
        Morir "el SHA-256 no coincide (esperado $esperado, bajado $real). No se instala nada."
    }
    Write-Host "SHA-256 correcto" -ForegroundColor Green

    # 4. Instalar.
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $final = Join-Path $InstallDir "zdl.exe"
    Copy-Item -Path $destinoBin -Destination $final -Force

    # 5. PATH del usuario.
    $rutaUsuario = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($null -eq $rutaUsuario) { $rutaUsuario = "" }
    $partes = $rutaUsuario.Split(";") | Where-Object { $_ -ne "" }
    if (-not ($partes -contains $InstallDir)) {
        $nuevo = (@($partes) + $InstallDir) -join ";"
        [Environment]::SetEnvironmentVariable("Path", $nuevo, "User")
        Write-Host "PATH del usuario actualizado. Abre una consola nueva para usarlo." -ForegroundColor Yellow
    }
    # En esta misma sesión también sirve.
    $env:Path = "$env:Path;$InstallDir"

    # 6. Probar que corre.
    $version = & $final --version 2>&1 | Select-Object -First 1
    if ($LASTEXITCODE -ne 0 -or -not $version) {
        Morir "el binario se copió pero no corre; ejecútalo a mano: $final --version"
    }
    Write-Host "instalado: $version" -ForegroundColor Green
    Write-Host "prueba la conexión con: zdl test"
    Write-Host "si algo falla: zdl doctor"
} finally {
    Remove-Item -Recurse -Force $temporal -ErrorAction SilentlyContinue
}
