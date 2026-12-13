// Package tui is the interactive terminal UI, built on bubbletea.
// Each screen has its own file (menu.go, mods.go, ...); this file
// holds the shared model and dispatches Update/View to the current
// screen.
package tui

import (
	"net/http"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
	"github.com/luanti-org/luma/internal/update"
	"github.com/luanti-org/luma/internal/version"
)

// cdbRequestTimeout bounds how long a ContentDB request go before timing out
const cdbRequestTimeout = 30 * time.Second

type screen int

const (
	screenMenu screen = iota
	screenMods
	screenModDetail
	screenModpackModDetail
	screenModDeps
	screenGamePicker
	screenUpdateConfirm
	screenGames
	screenGameDetail
	screenTexturepacks
	screenTexturepackDetail
	screenBrowse
	screenBrowseDetail
	screenBrowseInstall
	screenWorlds
	screenWorldDetail
	screenWorldModConfig
	screenWorldPlayers
	screenWorldPlayerDetail
	screenWorldModStorage
	screenWorldModStorageEntries
	screenWorldModStorageValue
)

// Used until the first tea.WindowSizeMsg arrives.
const (
	defaultWidth  = 80
	defaultHeight = 24
)

type model struct {
	screen  screen
	cursor  int
	choices []string
	engInfo engine.Info
	engWarn error // caveat from engine detection, nil if none
	cdb     *contentdb.Client
	width   int
	height  int

	mods       []content.Mod
	modsErr    error
	modsCursor int
	modsWorld  *worldTarget // non-nil when managing a world's worldmods/

	// modActionInProgress allows only one check/update at a time; navigation stays free
	modActionInProgress bool

	modsChecking    bool
	modsLastChecked time.Time
	modsUpdateErr   error
	modUpdates      []update.ModUpdate

	modsUpdating     bool
	modUpdateQueue   []modRunStep // what the current/last run installs and updates
	modUpdateIdx     int          // count of steps completed so far, into modUpdateQueue
	modUpdateResults []modUpdateResult

	selectedMod content.Mod

	modpackMods       []content.Mod
	modpackModsCursor int

	selectedModpackMod content.Mod

	depsMod     content.Mod // mod the dependencies screen is for
	depsLoading bool
	depsErr     error
	deps        []update.ModDep // required first, then optional
	depsLocal   bool            // listed from mod.conf rather than ContentDB
	depsCursor  int

	depsPicked   map[string]bool // dependency names checked for install
	depsPlanning bool
	depsPlanErr  error
	depsRunPath  string // mod whose dependencies screen started the last run, empty if it was an update run

	modsGame     content.Game // game whose mods count as installed, zero value for none
	pickerGames  []content.Game
	pickerErr    error
	pickerCursor int
	pickerReturn screen // shown again when the picker closes

	modsResolving  bool
	modsResolveErr error
	packageIndex   map[string]contentdb.Package // fetched once per session

	// what the confirm screen is asking about
	pendingUpdates     []update.ModUpdate
	pendingDeps        update.DepPlan
	confirmInstallDeps bool
	confirmCursor      int
	confirmReturn      screen

	games       []content.Game
	gamesErr    error
	gamesCursor int

	// gameActionInProgress is the games counterpart of modActionInProgress
	gameActionInProgress bool

	gamesChecking    bool
	gamesLastChecked time.Time
	gamesUpdateErr   error
	gameUpdates      []update.GameUpdate

	gamesUpdating     bool
	gameUpdateQueue   []update.GameUpdate // what the current/last run updates
	gameUpdateIdx     int                 // count of games completed so far, into gameUpdateQueue
	gameUpdateResults []gameUpdateResult

	selectedGame content.Game

	texturepacks       []content.Texturepack
	texturepacksErr    error
	texturepacksCursor int

	// texturepackActionInProgress is the texture packs counterpart of modActionInProgress
	texturepackActionInProgress bool

	texturepacksChecking    bool
	texturepacksLastChecked time.Time
	texturepacksUpdateErr   error
	texturepackUpdates      []update.TexturepackUpdate

	texturepacksUpdating     bool
	texturepackUpdateQueue   []update.TexturepackUpdate // what the current/last run updates
	texturepackUpdateIdx     int                        // count of texture packs completed so far, into texturepackUpdateQueue
	texturepackUpdateResults []texturepackUpdateResult

	selectedTexturepack content.Texturepack

	browsePackages  []contentdb.Package // nil until the first fetch succeeds
	browseLoading   bool
	browseErr       error
	browseRetry     int // retries of the current fetch so far
	browseFilter    int // index into browseFilters
	browseCursor    int
	browseInstalled update.InstalledReleases // scanned on each visit
	browseQuery     string                   // filters every tab, see update.MatchPackages
	browseTyping    bool                     // keys go to the search line
	browseQueryPos  int                      // text cursor, in runes into browseQuery

	browseSelected       contentdb.Package
	browseDetails        *contentdb.PackageDetails
	browseDetailsLoading bool
	browseDetailsErr     error
	browseDescOpen       bool // long description expanded
	browseDescScroll     int  // first long description line shown

	browseInstallPkg   contentdb.Package // of the current or last install
	browseResolving    bool
	browseResolveErr   error
	browsePlan         update.DepPlan
	browseOptional     []update.ModDep
	browseDialogCursor int
	browseInstalling   bool
	browseRun          *update.InstallRun
	browseRunQueue     []browseRunStep
	browseRunIdx       int // steps completed so far
	browseInstallErr   error
	browseMissing      []update.MissingDep // required dependencies the last run left out
	browseWorld        *worldTarget        // non-nil when installing mods into a world
	browseReturn       screen
	browseConflict     string

	worlds            []content.ListedWorld
	worldsWarn        error
	worldsCursor      int
	selectedWorldPath string // the -w world, "" if none
	worldStartErr     error  // why the -w world couldn't be opened, shown on the menu
	worldInfo         content.WorldInfo
	worldInfoErr      error
	worldCursor       int
	worldScroll       int // first detail line shown

	worldModCfg               content.WorldModConfig
	worldModCfgErr            error
	worldModCfgOrig           map[string]bool
	worldModCfgEnabled        map[string]bool
	worldModCfgExpanded       map[string]bool
	worldModCfgCursor         int
	worldModCfgMsg            string
	worldModCfgWarn           bool
	worldModCfgConfirmDiscard bool

	worldPlayers       []content.PlayerSummary
	worldPlayersWarn   error
	worldPlayersErr    error
	worldPlayersCursor int

	worldPlayer       content.Player
	worldPlayerErr    error
	worldPlayerScroll int

	worldStorageMods      []content.ModStorageMod
	worldStorageErr       error
	worldStorageCursor    int
	worldStorageModName   string
	worldStorageEntries   []content.ModStorageEntry
	worldStorageEntryErr  error
	worldStorageEntryCur  int
	worldStorageValScroll int
	worldStorageValRaw    bool

	bulbOn        bool
	bulbStuttered bool // the current on stretch is the short gap inside a dip
}

// New returns the initial TUI model, ready to pass to tea.NewProgram.
// engWarn is the warning from engine detection, shown on the main menu.
// world is the -w value, its detail screen opens first; "" for none.
func New(engInfo engine.Info, engWarn error, world string) model {
	lipgloss.HasDarkBackground() // query now, before bubbletea owns stdin and eats the reply
	cdb := contentdb.New("")
	cdb.HTTPClient = &http.Client{Timeout: cdbRequestTimeout} // don't share/mutate http.DefaultClient
	cdb.UserAgent = version.UserAgent(engInfo.Version)

	m := model{
		screen:  screenMenu,
		cursor:  0,
		choices: []string{"Browse ContentDB", "Mods", "Games", "Texture packs", "Worlds", "Quit"},
		engInfo: engInfo,
		engWarn: engWarn,
		cdb:     cdb,
		width:   defaultWidth,
		height:  defaultHeight,
		bulbOn:  true,
	}
	if world != "" {
		m = m.openStartWorld(world)
	}

	return m
}

func (m model) Init() tea.Cmd {
	return bulbTick(1500, 5000)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if sizeMsg, ok := msg.(tea.WindowSizeMsg); ok {
		m.width = sizeMsg.Width
		m.height = sizeMsg.Height
		return m, nil
	}

	if _, ok := msg.(bulbTickMsg); ok {
		cmd := m.flickerBulb()
		return m, cmd
	}

	if checkedMsg, ok := msg.(modUpdatesCheckedMsg); ok {
		m.modActionInProgress = false
		m.modsChecking = false
		m.modsUpdateErr = checkedMsg.err
		if checkedMsg.err == nil {
			m.modsLastChecked = time.Now()
			m.modUpdates = checkedMsg.updates
		}
		return m, nil
	}

	if resolvedMsg, ok := msg.(modDepsResolvedMsg); ok {
		return m.handleModDepsResolved(resolvedMsg)
	}

	if listedMsg, ok := msg.(modDepsListedMsg); ok {
		return m.handleModDepsListed(listedMsg)
	}

	if plannedMsg, ok := msg.(modDepsPlannedMsg); ok {
		return m.handleModDepsPlanned(plannedMsg)
	}

	if stepMsg, ok := msg.(modUpdateStepMsg); ok {
		return m.handleModUpdateStep(stepMsg)
	}

	if checkedMsg, ok := msg.(gameUpdatesCheckedMsg); ok {
		m.gameActionInProgress = false
		m.gamesChecking = false
		m.gamesUpdateErr = checkedMsg.err
		if checkedMsg.err == nil {
			m.gamesLastChecked = time.Now()
			m.gameUpdates = checkedMsg.updates
		}
		return m, nil
	}

	if stepMsg, ok := msg.(gameUpdateStepMsg); ok {
		return m.handleGameUpdateStep(stepMsg)
	}

	if checkedMsg, ok := msg.(texturepackUpdatesCheckedMsg); ok {
		m.texturepackActionInProgress = false
		m.texturepacksChecking = false
		m.texturepacksUpdateErr = checkedMsg.err
		if checkedMsg.err == nil {
			m.texturepacksLastChecked = time.Now()
			m.texturepackUpdates = checkedMsg.updates
		}
		return m, nil
	}

	if stepMsg, ok := msg.(texturepackUpdateStepMsg); ok {
		return m.handleTexturepackUpdateStep(stepMsg)
	}

	if fetchedMsg, ok := msg.(browseFetchedMsg); ok {
		return m.handleBrowseFetched(fetchedMsg)
	}

	if retryMsg, ok := msg.(browseRetryMsg); ok {
		return m.handleBrowseRetry(retryMsg)
	}

	if detailsMsg, ok := msg.(browseDetailsMsg); ok {
		return m.handleBrowseDetails(detailsMsg)
	}

	if resolvedMsg, ok := msg.(browseResolvedMsg); ok {
		return m.handleBrowseResolved(resolvedMsg)
	}

	if stepMsg, ok := msg.(browseInstallStepMsg); ok {
		return m.handleBrowseInstallStep(stepMsg)
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	if keyMsg.String() == "ctrl+c" {
		return m, tea.Quit
	}

	if keyMsg.String() == "q" && m.busy() {
		return m, nil // quitting mid-download could leave a folder half-replaced
	}

	switch m.screen {
	case screenMenu:
		return m.updateMenu(keyMsg)
	case screenMods:
		return m.updateMods(keyMsg)
	case screenModDetail:
		return m.updateModDetail(keyMsg)
	case screenModpackModDetail:
		return m.updateModpackModDetail(keyMsg)
	case screenModDeps:
		return m.updateModDeps(keyMsg)
	case screenGamePicker:
		return m.updateGamePicker(keyMsg)
	case screenUpdateConfirm:
		return m.updateUpdateConfirm(keyMsg)
	case screenGames:
		return m.updateGames(keyMsg)
	case screenGameDetail:
		return m.updateGameDetail(keyMsg)
	case screenTexturepacks:
		return m.updateTexturepacks(keyMsg)
	case screenTexturepackDetail:
		return m.updateTexturepackDetail(keyMsg)
	case screenBrowse:
		return m.updateBrowse(keyMsg)
	case screenBrowseDetail:
		return m.updateBrowseDetail(keyMsg)
	case screenBrowseInstall:
		return m.updateBrowseInstall(keyMsg)
	case screenWorlds:
		return m.updateWorlds(keyMsg)
	case screenWorldDetail:
		return m.updateWorldDetail(keyMsg)
	case screenWorldModConfig:
		return m.updateWorldModConfig(keyMsg)
	case screenWorldPlayers:
		return m.updateWorldPlayers(keyMsg)
	case screenWorldPlayerDetail:
		return m.updateWorldPlayerDetail(keyMsg)
	case screenWorldModStorage:
		return m.updateWorldModStorage(keyMsg)
	case screenWorldModStorageEntries:
		return m.updateWorldModStorageEntries(keyMsg)
	case screenWorldModStorageValue:
		return m.updateWorldModStorageValue(keyMsg)
	}

	return m, nil
}

func (m model) View() string {
	switch m.screen {
	case screenMods:
		return m.viewMods()
	case screenModDetail:
		return m.viewModDetail()
	case screenModpackModDetail:
		return m.viewModpackModDetail()
	case screenModDeps:
		return m.viewModDeps()
	case screenGamePicker:
		return m.viewGamePicker()
	case screenUpdateConfirm:
		return m.viewUpdateConfirm()
	case screenGames:
		return m.viewGames()
	case screenGameDetail:
		return m.viewGameDetail()
	case screenTexturepacks:
		return m.viewTexturepacks()
	case screenTexturepackDetail:
		return m.viewTexturepackDetail()
	case screenBrowse:
		return m.viewBrowse()
	case screenBrowseDetail:
		return m.viewBrowseDetail()
	case screenBrowseInstall:
		return m.viewBrowseInstall()
	case screenWorlds:
		return m.viewWorlds()
	case screenWorldDetail:
		return m.viewWorldDetail()
	case screenWorldModConfig:
		return m.viewWorldModConfig()
	case screenWorldPlayers:
		return m.viewWorldPlayers()
	case screenWorldPlayerDetail:
		return m.viewWorldPlayerDetail()
	case screenWorldModStorage:
		return m.viewWorldModStorage()
	case screenWorldModStorageEntries:
		return m.viewWorldModStorageEntries()
	case screenWorldModStorageValue:
		return m.viewWorldModStorageValue()
	default:
		return m.viewMenu()
	}
}

// busy reports whether a mod, game or texture pack check/update is running, only one runs at a time
func (m model) busy() bool {
	return m.modActionInProgress || m.gameActionInProgress || m.texturepackActionInProgress || m.browseInstalling
}

// listRows is how many list rows fit once chrome lines are reserved
func (m model) listRows(chrome int) int {
	return max(m.height-chrome, 1)
}

// listWindow returns the [start, end) slice of items to show,
// keeping the cursor roughly centered
func listWindow(cursor, total, rows int) (int, int) {
	if total <= rows {
		return 0, total
	}

	start := min(max(cursor-rows/2, 0), total-rows)

	return start, start + rows
}
