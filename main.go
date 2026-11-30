package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/pflag"

	"github.com/luanti-org/luma/internal/cli"
	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
	"github.com/luanti-org/luma/internal/help"
	"github.com/luanti-org/luma/internal/tui"
	"github.com/luanti-org/luma/internal/version"
)

// engineVersionsTimeout bounds the startup ContentDB lookup, so a stalled server can't hang detection
const engineVersionsTimeout = 15 * time.Second

func main() {
	root := pflag.StringP("dir", "d", "", "path to the Luanti install. Defaults to "+engine.InstallEnv+" if set, else the current directory.")
	flatpak := pflag.Bool("flatpak", false, "use the Luanti flatpak install ("+engine.DefaultFlatpakAppID+")")
	engineVersion := pflag.StringP("engine-version", "e", "", "override the detected engine version, e.g. 5.17. Use only if detection fails or you know what you're doing")
	world := pflag.StringP("world", "w", "", "the world to use, a name or a path. Defaults to "+engine.WorldEnv+" if set, only for commands that use a world")
	showVersion := pflag.Bool("version", false, "print the luma version and exit")

	pflag.Usage = func() { help.Print(pflag.CommandLine.Output(), pflag.CommandLine) }
	pflag.CommandLine.SetInterspersed(false) // everything from the command on belongs to the cli

	if err := cli.CheckFlagStyle(pflag.CommandLine, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "luma:", err)
		os.Exit(2)
	}

	pflag.Parse()

	if *showVersion {
		fmt.Println("luma", version.String())
		return
	}

	if *flatpak && *root != "" {
		fmt.Fprintln(os.Stderr, "luma: --dir and --flatpak can't be used together")
		os.Exit(2)
	}

	detect := func() (engine.Info, error, error) {
		cdb := contentdb.New("")
		cdb.HTTPClient = &http.Client{Timeout: engineVersionsTimeout}
		return engine.Detect(engine.Options{
			Dir:           *root,
			Flatpak:       *flatpak,
			EngineVersion: *engineVersion,
			Versions:      cdb.EngineVersions,
		})
	}

	worldFlag := cli.WorldFlag{Value: *world, Explicit: pflag.CommandLine.Changed("world")}
	if !worldFlag.Explicit {
		worldFlag.Value = os.Getenv(engine.WorldEnv)
	}

	if pflag.NArg() > 0 {
		os.Exit(cli.Run(pflag.Args(), detect, worldFlag, os.Stdout, os.Stderr))
	}

	engineInfo, warn, fatal := detect()
	if fatal != nil {
		fmt.Fprintln(os.Stderr, "luma:", fatal)
		os.Exit(1)
	}

	p := tea.NewProgram(tui.New(engineInfo, warn, *world), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Println("error running program:", err)
		os.Exit(1)
	}
}
