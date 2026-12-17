[English](README.md) · [Português](README.pt-BR.md) · **Español**

# nv v2 — Explorador de Directorios en Árbol Navegable con Ratón

`nv` es una TUI y explorador de directorios nativo en Go para Linux, macOS y Windows. Navega carpetas con ratón o teclado, previsualiza árboles de subcarpetas en línea, ejecuta comandos de shell en segundo plano en el directorio actual y haz `cd` directo al destino al salir.

Construido con Bubble Tea y Lipgloss (estilo Dracula) — utiliza iconos y colores de `lsd` automáticamente cuando está instalado, con un modo integrado limpio si `lsd` no está presente.

## Instalación Rápida

### Linux / Termux / macOS / BSD
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash
```

Modo de autorreparación (**`--fix`** — instala dependencias faltantes, limpia binarios en conflicto en el PATH, corrige `$PREFIX/bin` y el wrapper en Termux y compila nativamente en Go si es necesario):
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --fix
```

Opciones del instalador:
```bash
# Instalar globalmente en /usr/local/bin (usa sudo)
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --usr

# Directorio personalizado o compilación nativa desde el código fuente
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --dir ~/bin --no-shell-hook --version 2.0.0
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --from-source
```

> `install.sh` instala el binario (en `$PREFIX/bin` en Termux o `~/.local/bin` en el resto) y agrega la función wrapper `nv()` (`nv --init bash|zsh`) para que al salir de `nv` tu shell cambie automáticamente al directorio elegido. Para Fish o PowerShell, ejecuta `nv --init fish` o `nv --init pwsh`.

### Windows (PowerShell)
```powershell
irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1 | iex
# Modo autorreparación:
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1))) -Fix
```

### Compilar desde el código fuente (Go 1.24+)
```bash
git clone https://github.com/gabrielmsilva00/nv.git
cd nv
make install   # compila e instala en ~/.local/bin/nv
```

### Autoactualización (`--self-upgrade`)
```bash
nv --self-upgrade
```

## Novedades de la v2

- **Binario Nativo Multiplataforma en Go (16 destinos)**: inicio instantáneo con binarios estáticos listos para Linux (`amd64`/`arm64`/`arm`/`386`/`riscv64`), Android/Termux (`android/arm64`, requerido por seccomp en Android, con `termux-open` y `termux-clipboard-set`), macOS (`amd64`/`arm64`), Windows (`amd64`/`arm64`/`386`), FreeBSD, OpenBSD y NetBSD — con compilación nativa automática de respaldo en `install.sh`.
- **TUI estilo Dracula con Ratón Completo**: clic en breadcrumbs para subir niveles, clic en los chevrons (`▾`/`▸`) para plegar/desplegar vistas previas en línea, botones clicables `[prev]`, `[.*]`, `[sort]` y `[⚙]` en la cabecera, doble clic para abrir archivos, clic derecho o `Ctrl+Clic` para copiar rutas, rueda del ratón y botones atrás/adelante.
- **Interruptor de Vista Previa de Directorios (`p` / `[prev]` / `--no-preview`)**: decide si las vistas previas de subcarpetas permanecen desplegadas o plegadas por defecto — tanto en TUI como en salida estática.
- **Menú de Configuración Interactivo (`,` / `[⚙]`)**: modal navegable con ratón y teclado para ajustar vistas previas, archivos ocultos, ordenación, orden inverso, listado completo, profundidad, impresión al salir, modo de elevación `sudo` y restablecer valores predeterminados.
- **Preferencias Persistentes**: todas las elecciones (archivos ocultos, ordenación, vista previa, configuración e historial de comandos) se guardan automáticamente en `~/.config/nv/config.json`. Las banderas explícitas de CLI prevalecen en esa ejecución.
- **Línea de Comandos Mejorada (`t`) y Panel de Tareas**:
  - Edición completa con cursor (`←`/`→`, `Home`/`End`, `Ctrl+A`/`E`, salto de palabra `Ctrl+←`/`→`, `Backspace`/`Delete`, `Ctrl+W`/`U`/`K`).
  - Historial persistente de comandos (`↑`/`↓`, conservando el borrador actual).
  - Autocompletado inteligente con `Tab` para archivos/carpetas del directorio actual (entrecomillando espacios automáticamente).
  - `Ctrl+F` inserta el nombre del elemento seleccionado; `Ctrl+P` inserta su ruta completa (escapada para shell).
  - Spinner en vivo y última línea en el Panel de Tareas; clic para ver el log completo (`less` o visor modal con desplazamiento); clic derecho para detener/descartar; recarga automática del directorio al terminar.
- **Elevación `sudo` Sin Contraseñas**: los comandos que empiezan con `sudo ...` nunca leen ni almacenan contraseñas en `nv` — resuelve automáticamente vía ticket `sudo` en caché → `SUDO_ASKPASS` → diálogo nativo Polkit (`pkexec` conservando `cwd`, sin salir de `nv`) → `sudo -v` nativo en `/dev/tty`.

## Uso

```bash
nv                       # Abre el explorador interactivo en el directorio actual
nv ~/proyectos           # Imprime el árbol y entra en ~/proyectos (modo instantáneo)
nv -i ~/proyectos        # Fuerza el modo interactivo en ~/proyectos
nv -p -a -S              # Salida estática con archivos ocultos ordenados por tamaño
nv --no-preview          # Inicia con vistas previas de directorios plegadas
nv --init zsh            # Imprime la función de integración del shell (bash, zsh, fish, pwsh)
nv --self-upgrade        # Actualiza el binario desde GitHub Releases
```

### Controles Interactivos
| Entrada | Acción |
| --- | --- |
| `↑`/`↓`, `j`/`k`, Rueda | Mover selección / desplazar (`g`/`G`, `PgUp`/`PgDn`) |
| `Enter` / Clic / Doble clic | Entrar en carpeta o abrir archivo con la app predeterminada |
| `Space` / `Tab` / Clic `▾`/`▸` | Expandir o plegar vista previa en línea de la carpeta |
| `←`/`→`, `h`/`l`, `Backspace` | Plegar/subir o expandir/entrar |
| `[` / `]` / `Alt+←`/`→` / Botones laterales | Historial de directorios atrás / adelante |
| `p` / Clic en `[prev]` | Alternar vistas previas de directorios ON/OFF (persistente) |
| `,` / Clic en `[⚙]` | Abrir menú de Configuración |
| `.` / `a` / Clic en `[.*]` | Alternar archivos ocultos (persistente) |
| `s` / `r` / Clic en `[sort]` | Cambiar ordenación / invertir (clic derecho en `[sort]` invierte) |
| `/` | Filtro en vivo (`Enter` fija, `Esc` limpia) |
| `t` | Abrir prompt de comando en el directorio actual (`↑↓` hist, `Tab` completa, `^F`/`^P` inserta archivo/ruta) |
| `y` / `Y` / Clic derecho / `Alt+Clic` | Copiar ruta absoluta / relativa |
| `o` / Clic central | Abrir elemento con la app predeterminada del sistema |
| Clic en Tarea / `L` | Ver salida completa (`less` o visor modal con desplazamiento) |
| Clic derecho en Tarea | Detener tarea en ejecución / descartar tarea terminada |
| `?` | Abrir ventana de Ayuda |
| `q` / `Esc` | Salir, hacer `cd` al directorio actual e imprimir el árbol (si está activado) |
| `Ctrl+C` | Cancelar sin cambiar de directorio |

## Preferencias

Guardadas automáticamente en `${NV_CONFIG_DIR:-${XDG_CONFIG_HOME:-~/.config}/nv}/config.json`. Las banderas explícitas (`-a`, `-S`, `-X`, `-r`, `-f`, `-L`, `--preview`, `--no-preview`) prevalecen en esa ejecución.

## Desarrollo

```bash
go vet ./...
go test -race ./...
make cross    # Compilación cruzada para Linux, macOS y Windows (amd64 + arm64)
make install  # Compila e instala en ~/.local/bin/nv
```

## Licencia

Apache-2.0
