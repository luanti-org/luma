---
title: Luma (tool)
editURL: https://github.com/luanti-org/luma/edit/main/docs/_index.md
---

> [!NOTE]
> Luma is currently in beta. Core features work, though you may still run into rough edges, bugs, or occasional changes as development continues.

Luma manages the mods, games and texture packs of a Luanti install, with ContentDB integration. It also lists worlds and shows which mods each one loads. Future work includes changing worlds too.

It has two modes:

* a [terminal UI](terminal-ui), opened when no command is given
* a [command line](cli), for scripts and one-off commands

Both need to know which Luanti install to work on, see [Global flags](global-flags).

## Running

Download the archive for your platform from the [releases page](https://github.com/luanti-org/luma/releases), extract it, and put `luma` (`luma.exe` on Windows) somewhere on your `PATH`:

    luma --dir /path/to/luanti
    luma --flatpak

With [Go](https://go.dev/) installed, luma can also be installed with `go install github.com/luanti-org/luma@latest`, or run from a checkout of the [repository](https://github.com/luanti-org/luma) by using `go run .` in place of `luma`.

## Roadmap

See the [roadmap](https://github.com/luanti-org/luma/blob/main/ROADMAP.md) for what this tool is aiming to do.
