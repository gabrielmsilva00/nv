[English](README.md) · **Português** · [Español](README.es.md)

# nv v2 — Explorador de Diretórios em Árvore Navegável por Mouse

`nv` é uma TUI e explorador de diretórios nativo em Go para Linux, macOS e Windows. Navegue por pastas com mouse ou teclado, visualize previews inline das subpastas, execute comandos shell em segundo plano no diretório atual e faça `cd` direto para o destino ao sair.

Construído com Bubble Tea e Lipgloss (estilo Dracula) — usa ícones e cores do `lsd` automaticamente quando instalado, com fallback nativo caso o `lsd` não esteja presente.

## Instalação Rápida

### Linux / Termux / macOS / BSD
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash
```

Modo de auto-reparo (**`--fix`** — instala dependências faltantes, limpa binários antigos em conflito no PATH, corrige `$PREFIX/bin` e wrapper no Termux e compila nativamente em Go se necessário):
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --fix
```

Opções do instalador:
```bash
# Instalar globalmente em /usr/local/bin (usa sudo)
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --usr

# Diretório customizado ou compilação nativa a partir do código-fonte
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --dir ~/bin --no-shell-hook --version 2.0.0
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --from-source
```

> O `install.sh` instala o binário (em `$PREFIX/bin` no Termux ou `~/.local/bin` nos demais) e adiciona a função wrapper `nv()` (`nv --init bash|zsh`) para que sair do `nv` faça `cd` automático no seu shell. Para Fish ou PowerShell, use `nv --init fish` ou `nv --init pwsh`.

### Windows (PowerShell)
```powershell
irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1 | iex
# Modo auto-reparo:
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1))) -Fix
```

### Compilar a partir do código-fonte (Go 1.24+)
```bash
git clone https://github.com/gabrielmsilva00/nv.git
cd nv
make install   # compila e instala em ~/.local/bin/nv
```

### Atualização automática (`--self-upgrade`)
```bash
nv --self-upgrade
```

## Novidades da v2

- **Binário Nativo Cross-Platform em Go (16 alvos)**: inicialização instantânea com binários estáticos prontos para Linux (`amd64`/`arm64`/`arm`/`386`/`riscv64`), Android/Termux (`android/arm64`, exigido pelo seccomp do Android, com `termux-open` e `termux-clipboard-set`), macOS (`amd64`/`arm64`), Windows (`amd64`/`arm64`/`386`), FreeBSD, OpenBSD e NetBSD — com fallback automático para compilação nativa no `install.sh`.
- **TUI estilo Dracula com Mouse Completo**: clique nos breadcrumbs para voltar níveis, clique nos chevrons (`▾`/`▸`) para recolher/expandir previews inline, clique nos pills `[prev]`, `[.*]`, `[sort]` e `[⚙]` no cabeçalho, duplo clique para abrir arquivos, botão direito ou `Ctrl+Clique` para copiar caminhos, rolagem com scroll e botões voltar/avançar do mouse.
- **Toggle de Preview de Diretórios (`p` / `[prev]` / `--no-preview`)**: escolha se os previews das subpastas ficam abertos ou recolhidos por padrão — funciona tanto na TUI quanto na saída estática.
- **Menu de Configurações Interativo (`,` / `[⚙]`)**: modal navegável por mouse e teclado para ajustar previews, dotfiles, ordenação, ordem reversa, listagem completa, profundidade da árvore, impressão ao sair, modo de elevação `sudo` e reset para padrões.
- **Preferências Persistentes**: todas as escolhas (dotfiles, ordenação, preview, configurações e histórico de comandos) são salvas automaticamente em `~/.config/nv/config.json`. Flags explícitas na linha de comando prevalecem naquela execução.
- **Linha de Comando Aprimorada (`t`) e Painel de Jobs**:
  - Edição completa com cursor (`←`/`→`, `Home`/`End`, `Ctrl+A`/`E`, salto por palavra `Ctrl+←`/`→`, `Backspace`/`Delete`, `Ctrl+W`/`U`/`K`).
  - Histórico persistente de comandos (`↑`/`↓`, preservando o rascunho atual).
  - Autocomplete inteligente com `Tab` para arquivos/pastas do diretório atual (com aspas automáticas para nomes com espaço).
  - `Ctrl+F` insere o nome do item selecionado; `Ctrl+P` insere o caminho completo (escapado para shell).
  - Spinner ao vivo e última linha no Painel de Jobs; clique para abrir o log completo (`less` ou visualizador inline com scroll); botão direito para parar/dispensar; recarga automática do diretório ao concluir.
- **Elevação `sudo` Zero-Senha**: comandos iniciados com `sudo ...` nunca leem nem guardam senhas no `nv` — resolve automaticamente via ticket `sudo` em cache → `SUDO_ASKPASS` → diálogo nativo Polkit (`pkexec` preservando `cwd`, sem sair do `nv`) → `sudo -v` nativo no `/dev/tty`.

## Uso

```bash
nv                       # Abre o explorador interativo no diretório atual
nv ~/projetos            # Imprime a árvore e faz cd em ~/projetos (modo instantâneo)
nv -i ~/projetos         # Força modo interativo em ~/projetos
nv -p -a -S              # Saída estática com arquivos ocultos ordenados por tamanho
nv --no-preview          # Inicia com previews de diretórios recolhidos
nv --init zsh            # Imprime a função wrapper do shell (bash, zsh, fish, pwsh)
nv --self-upgrade        # Atualiza o binário pelas GitHub Releases
```

### Controles Interativos
| Entrada | Ação |
| --- | --- |
| `↑`/`↓`, `j`/`k`, Scroll | Mover seleção / rolar (`g`/`G`, `PgUp`/`PgDn`) |
| `Enter` / Clique / Duplo clique | Entrar na pasta ou abrir arquivo no app padrão do sistema |
| `Space` / `Tab` / Clique `▾`/`▸` | Expandir ou recolher preview inline da pasta |
| `←`/`→`, `h`/`l`, `Backspace` | Recolher/voltar ou expandir/entrar |
| `[` / `]` / `Alt+←`/`→` / Botões laterais | Histórico de diretórios voltar / avançar |
| `p` / Clique em `[prev]` | Alternar previews de diretórios ON/OFF (persistente) |
| `,` / Clique em `[⚙]` | Abrir menu de Configurações |
| `.` / `a` / Clique em `[.*]` | Alternar arquivos ocultos (persistente) |
| `s` / `r` / Clique em `[sort]` | Alternar ordenação / inverter (botão direito em `[sort]` inverte) |
| `/` | Filtro ao vivo (`Enter` fixa, `Esc` limpa) |
| `t` | Abrir prompt de comando no diretório atual (`↑↓` hist, `Tab` completa, `^F`/`^P` insere arquivo/caminho) |
| `y` / `Y` / Botão direito / `Alt+Clique` | Copiar caminho absoluto / relativo |
| `o` / Clique do meio | Abrir item no aplicativo padrão do sistema |
| Clique no Job / `L` | Ver log completo (`less` ou modal inline com rolagem) |
| Botão direito no Job | Parar job em execução / dispensar job concluído |
| `?` | Abrir tela de Ajuda |
| `q` / `Esc` | Sair, fazer `cd` no diretório atual e imprimir a árvore (se habilitado) |
| `Ctrl+C` | Cancelar sem alterar o diretório |

## Preferências

Salvas automaticamente em `${NV_CONFIG_DIR:-${XDG_CONFIG_HOME:-~/.config}/nv}/config.json`. Flags explícitas (`-a`, `-S`, `-X`, `-r`, `-f`, `-L`, `--preview`, `--no-preview`) prevalecem naquela execução.

## Desenvolvimento

```bash
go vet ./...
go test -race ./...
make cross    # Compilação cruzada para Linux, macOS e Windows (amd64 + arm64)
make install  # Compila e instala em ~/.local/bin/nv
```

## Licença

Apache-2.0
