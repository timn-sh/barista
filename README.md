# ☕ barista — your JDK, freshly brewed

A small, good-looking terminal app for switching between JDKs and downloading new ones. Some projects want Java 8, others
11, 21 or 25: `barista 21` and you're done, in every terminal, across reboots.

```
barista                     # interactive switcher
barista 21                  # switch to Java 21 (same as: barista use 21)
barista install 8           # download Temurin 8
barista install corretto 17 # pick a distribution
barista available zulu      # see what's on the menu
barista list | current | remove <name> | setup
```

## Install

Linux (x86_64 and arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/timn-sh/barista/main/install.sh | sh
barista setup   # once: wires ~/.jdks/used into your shell and desktop session
```

The script installs the latest release into `~/.local/bin` (set `BIN_DIR` to change that) and verifies its checksum.
Prefer to build it yourself? With Go installed:

```sh
go install github.com/timn-sh/barista@latest
```

Or grab a tarball from the [releases page](https://github.com/timn-sh/barista/releases).

## How it works

* Every JDK lives in `~/.jdks/<dist>-<version>`. This is the same folder IntelliJ uses, so JDKs it downloaded show up here too.
* `~/.jdks/used` is a **symlink** to the active JDK, and a switch swaps it atomically.
* `barista setup` points `JAVA_HOME` at `~/.jdks/used` and puts `$JAVA_HOME/bin` on `PATH` for every shell it finds:

  | Shell | File |
  |---|---|
  | sh, dash, ksh, login shells | `~/.profile` |
  | zsh | `$ZDOTDIR/.zshrc` and `$ZDOTDIR/.zshenv` (so scripts see it too) |
  | bash | `~/.bashrc`, plus `~/.bash_profile` if that doesn't already load one of them |
  | fish | `~/.config/fish/conf.d/barista.fish` |
  | nushell (0.101+) | `~/.config/nushell/autoload/barista.nu` |
  | tcsh / csh | `~/.tcshrc` or `~/.cshrc` |
  | GUI apps (systemd) | `~/.config/environment.d/50-barista.conf` |

  The paths never change, only the symlink does, so a switch takes effect immediately in every open terminal and stays
  in place after a reboot. Running `setup` again is safe; it updates its marked block instead of appending a second one.
  If you install a new shell later, run it once more.
* Downloads come from the [foojay Disco API](https://api.foojay.io) and are checked against their SHA-256 sums.
  Supported: Temurin, Corretto, Zulu, Liberica, Microsoft, SapMachine, Semeru, GraalVM CE, Oracle OpenJDK.

## Keys

`↑↓`/`jk` move · `⏎` use · `i` install · `x` remove · `s` set up shell · `q` quit. On the version list, type a number (`8`,
`17`, `21`) to jump to it.

## Development

```sh
go test ./...
go build -o barista .
```

Set `BARISTA_HOME` to use a JDK root other than `~/.jdks`, which is handy for trying things out without touching your
real setup. Releases are built by GoReleaser when a `vX.Y.Z` tag is pushed.

## License

[MIT](LICENSE). JDK builds are downloaded directly from their vendors and are covered by their own licenses.
