---
title: Global flags
editURL: https://github.com/luanti-org/luma/edit/main/docs/global-flags.md
---

Global flags apply to both the terminal UI and the command line. They go before any command:

| flag | meaning |
| --- | --- |
| `--dir <path>`, `-d <path>` | use the Luanti install at `<path>`, defaults to [`LUMA_LUANTI_INSTALL_DIR`](#luma_luanti_install_dir) if set, else the current directory |
| `--flatpak` | use the Luanti flatpak install |
| `--engine-version <version>`, `-e <version>` | override the detected engine version |
| `--world <name\|path>`, `-w <name\|path>` | the world to use, defaults to [`LUMA_LUANTI_WORLD`](#luma_luanti_world) if set |
| `--version` | print the luma version and exit |

`--dir` and `--flatpak` can't be used together. If no install is found, luma exits with an error.

## No flags

Without `--dir` or `--flatpak`, the install is the one in [`LUMA_LUANTI_INSTALL_DIR`](#luma_luanti_install_dir) if set, else the current directory, so luma can be run with no arguments from inside it:

    cd /path/to/luanti
    luma

## LUMA_LUANTI_INSTALL_DIR

Sets the install to use when neither `--dir` nor `--flatpak` is given, so luma can be run from anywhere:

    export LUMA_LUANTI_INSTALL_DIR=/path/to/luanti   # as --dir /path/to/luanti
    export LUMA_LUANTI_INSTALL_DIR=FLATPAK           # as --flatpak

* a relative path is relative to the current directory. A folder named `FLATPAK` must be given as `./FLATPAK`
* it is used even when the current directory holds an install, pass `--dir .` to use that one instead

## --dir

The path is the Luanti folder, the one that holds `bin/`, `builtin/`, `mods/` and `games/`. The engine binary is looked up in `bin/`, or in `bin/Release/` and the other CMake build config folders.

Content is read from the install folder for `RUN_IN_PLACE` builds, otherwise from Luanti's user data folder, or `LUANTI_USER_PATH` if set.

A folder with no engine binary still works if it has content folders, but may need `--engine-version`.

## --flatpak

Requires the `flatpak` command and the Luanti flatpak (`org.luanti.luanti`) to be installed.

## --engine-version

Don't use this flag unless there is no engine binary and you know what you're doing. The engine version is normally detected automatically from the binary and installed files.

The version is used to ask ContentDB for compatible releases, and is resolved in this order:

1. `--engine-version`, if given
2. the output of the engine binary run with `--version`
3. except with `--flatpak`, the newest entry in `builtin/game/misc_s.lua`, with a warning

If none of these work, luma exits with an error asking for `--engine-version`.

    luma -e 5.17 --dir /path/to/luanti
    luma -e 5.18-dev --flatpak

The version must be one ContentDB knows. If its major.minor differs from the detected version, luma prints a warning and uses the override. Content picked for the wrong engine version may not load.

## --world

Picks a world for the commands that use one: [`worlds show`](../cli#worlds-show), [`install`](../cli#install), and [`mods`](../cli#mods). Passing `-w` to `games` or `texturepacks` is a usage error; other commands ignore it.

    luma -w survival worlds show
    luma -w /srv/luanti/worlds/survival worlds show
    luma -w survival install animalia
    luma -w survival mods update

* a value with a path separator, or that is an existing folder, is a path. A path may also point at the world's `world.mt`
* anything else is a world name, looked up as `world_name` in `world.mt` first, then as a folder name, among the worlds Luanti finds (see [worlds](../cli#worlds)). A name that matches more than one world is an error, use a path instead
* with `install` and `mods`, `-w` targets the world's `worldmods/` folder and resolves dependencies against what that world loads
* in the terminal UI, the world's details open first

## LUMA_LUANTI_WORLD

Sets the world to use when `-w` isn't given:

    export LUMA_LUANTI_WORLD=survival

It applies only where a command reads a world without `-w`: [`worlds show`](../cli#worlds-show) with no world named. It doesn't mark a world in `worlds list` or open one in the terminal UI, and `install` and `mods` ignore it so an exported variable never changes where content is installed or updated.
