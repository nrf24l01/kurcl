# Arch Linux packages

Two PKGBUILDs are maintained here:

| Package | Source | Use |
|---|---|---|
| `kurcl` | builds from the `v0.2.0` source tarball | normal Arch package |
| `kurcl-bin` | prebuilt `linux/amd64` or `linux/arm64` release archive | no Go toolchain needed |

Both install the same layout:

- `/usr/bin/kurcld`, `/usr/bin/kurctctl`
- `/usr/lib/systemd/user/kurcld.service` (`ExecStart=/usr/bin/kurcld`)
- `/usr/share/licenses/kurcl/LICENSE`

Mihomo is **optional**: install it from your preferred package, or run
`kurctctl core install-mihomo` (also available as `I` on the Settings page) to
download the pinned, checksum-verified v1.19.34 binary into `~/.local/bin`.

## Build

```sh
cd deployments/arch/kurcl        # or .../kurcl-bin
makepkg -si
```

`makepkg` must run as an unprivileged user. Build in a clean chroot for a
reproducible package:

```sh
makechrootpkg -c -r "$CHROOT"
```

## Install

```sh
sudo pacman -U kurcl-0.2.0-1-x86_64.pkg.tar.zst
systemctl --user daemon-reload
systemctl --user enable --now kurcld.service
```

The daemon creates `~/.config/kurcl`, `~/.local/share/kurcl` and
`$XDG_RUNTIME_DIR/kurcl` on first start. Set `core.binary` in the configuration
(press `e` in the TUI) and restart the service.

## Checksums

`sha256sums` are the published release values. When bumping `pkgver`, run
`updpkgsums` and re-check the source URLs.

## Note on the source tarball

PKGBUILDs and screenshots are excluded from tag archives (`.gitattributes`), so
the `kurcl` source tarball only contains build inputs. The copy in this directory
is authoritative; a tag snapshot may predate a checksum bump.
