package content

import (
	"bufio"
	"cmp"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/luanti-org/luma/internal/util"
)

// Luanti stores player coordinates in BS units (nodes * 10).
const bsPerNode = 10.0

var ErrUnsupportedBackend = errors.New("unsupported backend")

type UnsupportedBackendError struct {
	Kind    string
	Backend string
}

func (e UnsupportedBackendError) Error() string {
	return fmt.Sprintf("unsupported %s backend %q", e.Kind, e.Backend)
}

func (e UnsupportedBackendError) Unwrap() error { return ErrUnsupportedBackend }

type Vec3 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type InventoryItem struct {
	Slot int    `json:"slot"`
	Item string `json:"item"`
}

type PlayerInventory struct {
	Name  string          `json:"name"`
	Width int             `json:"width"`
	Size  int             `json:"size"`
	Items []InventoryItem `json:"items"`
}

type AuthInfo struct {
	LastLogin  int64    `json:"last_login,omitempty"`
	Privileges []string `json:"privileges,omitempty"`
}

type PlayerSummary struct {
	Name             string   `json:"name"`
	Pos              Vec3     `json:"pos"`
	HP               int      `json:"hp"`
	Breath           int      `json:"breath"`
	CreationDate     string   `json:"creation_date,omitempty"`
	ModificationDate string   `json:"modification_date,omitempty"`
	LastLogin        int64    `json:"last_login,omitempty"`
	Privileges       []string `json:"privileges,omitempty"`
}

type Player struct {
	Name             string            `json:"name"`
	Pos              Vec3              `json:"pos"`
	Pitch            float64           `json:"pitch"`
	Yaw              float64           `json:"yaw"`
	HP               int               `json:"hp"`
	Breath           int               `json:"breath"`
	CreationDate     string            `json:"creation_date,omitempty"`
	ModificationDate string            `json:"modification_date,omitempty"`
	LastLogin        int64             `json:"last_login,omitempty"`
	Privileges       []string          `json:"privileges,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	Inventories      []PlayerInventory `json:"inventories,omitempty"`
}

type ModStorageMod struct {
	Name       string `json:"name"`
	EntryCount int    `json:"entry_count"`
}

type ModStorageEntry struct {
	Key   []byte
	Value []byte
}

func (e ModStorageEntry) MarshalJSON() ([]byte, error) {
	type jsonEntry struct {
		Key         string `json:"key"`
		KeyBase64   bool   `json:"key_base64,omitempty"`
		Value       string `json:"value"`
		ValueBase64 bool   `json:"value_base64,omitempty"`
	}
	je := jsonEntry{}
	if IsTextBytes(e.Key) {
		je.Key = string(e.Key)
	} else {
		je.Key = base64.StdEncoding.EncodeToString(e.Key)
		je.KeyBase64 = true
	}
	if IsTextBytes(e.Value) {
		je.Value = string(e.Value)
	} else {
		je.Value = base64.StdEncoding.EncodeToString(e.Value)
		je.ValueBase64 = true
	}
	return json.Marshal(je)
}

// IsTextBytes reports whether b is valid UTF-8 with no NUL bytes or disallowed control chars.
func IsTextBytes(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func FormatStorageBytes(b []byte) string {
	if IsTextBytes(b) {
		return string(b)
	}
	return fmt.Sprintf("<binary %d bytes, base64:%s>", len(b), base64.StdEncoding.EncodeToString(b))
}

func openSQLiteReadOnly(path string) (*sql.DB, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s: is a directory", path)
	}

	dsn := sqliteReadOnlyDSN(path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func sqliteReadOnlyDSN(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := url.URL{
		Scheme: "file",
		Path:   slashed,
	}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(2000)")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	return u.String()
}

func sqliteTableExists(db *sql.DB, table string) (bool, error) {
	var one int
	err := db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ReadAuth reads last_login and privileges per player, never reading password hashes.
func ReadAuth(w World) (map[string]AuthInfo, error) {
	backend := w.EffectiveAuthBackend()
	switch backend {
	case "sqlite3":
		return readAuthSQLite(filepath.Join(w.Path, "auth.sqlite"))
	case "files":
		return readAuthFiles(filepath.Join(w.Path, "auth.txt"))
	default:
		return nil, UnsupportedBackendError{Kind: "auth", Backend: backend}
	}
}

func readAuthSQLite(path string) (map[string]AuthInfo, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "auth")
	if err != nil || !ok {
		return nil, err
	}

	hasPrivs, err := sqliteTableExists(db, "user_privileges")
	if err != nil {
		return nil, err
	}

	var rows *sql.Rows
	if hasPrivs {
		rows, err = db.Query(`SELECT a.name, a.last_login, p.privilege
			FROM auth a
			LEFT JOIN user_privileges p ON a.id = p.id
			ORDER BY a.name, p.privilege`)
	} else {
		rows, err = db.Query(`SELECT name, last_login, NULL FROM auth ORDER BY name`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]AuthInfo)
	for rows.Next() {
		var name string
		var lastLogin int64
		var priv sql.NullString
		if err := rows.Scan(&name, &lastLogin, &priv); err != nil {
			return nil, err
		}
		info := out[name]
		info.LastLogin = lastLogin
		if priv.Valid && priv.String != "" {
			info.Privileges = append(info.Privileges, priv.String)
		}
		out[name] = info
	}
	return out, rows.Err()
}

func readAuthFiles(path string) (map[string]AuthInfo, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make(map[string]AuthInfo)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		parts := strings.Split(line, ":")
		if len(parts) < 3 || parts[0] == "" {
			continue
		}
		name := parts[0]
		privs := util.SplitList(parts[2])
		slices.Sort(privs)
		var lastLogin int64
		if len(parts) > 3 && parts[3] != "" {
			lastLogin, _ = strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
		}
		out[name] = AuthInfo{
			LastLogin:  lastLogin,
			Privileges: privs,
		}
	}
	return out, scanner.Err()
}

func ListPlayers(w World) ([]PlayerSummary, error, error) {
	backend := w.EffectivePlayerBackend()
	var summaries []PlayerSummary
	var err error

	switch backend {
	case "sqlite3":
		summaries, err = listPlayersSQLite(filepath.Join(w.Path, "players.sqlite"))
	case "files":
		var players []Player
		players, err = readPlayersFiles(filepath.Join(w.Path, "players"))
		if err == nil {
			summaries = make([]PlayerSummary, len(players))
			for i, p := range players {
				summaries[i] = p.Summary()
			}
		}
	default:
		return nil, nil, UnsupportedBackendError{Kind: "player", Backend: backend}
	}
	if err != nil {
		return nil, nil, err
	}

	authMap, authWarn := ReadAuth(w)
	for i := range summaries {
		if info, ok := authMap[summaries[i].Name]; ok {
			summaries[i].LastLogin = info.LastLogin
			summaries[i].Privileges = info.Privileges
		}
	}

	slices.SortFunc(summaries, func(a, b PlayerSummary) int { return cmp.Compare(a.Name, b.Name) })
	return summaries, authWarn, nil
}

func (p Player) Summary() PlayerSummary {
	return PlayerSummary{
		Name:             p.Name,
		Pos:              p.Pos,
		HP:               p.HP,
		Breath:           p.Breath,
		CreationDate:     p.CreationDate,
		ModificationDate: p.ModificationDate,
		LastLogin:        p.LastLogin,
		Privileges:       p.Privileges,
	}
}

func ReadPlayers(w World) ([]Player, error, error) {
	backend := w.EffectivePlayerBackend()
	var players []Player
	var err error

	switch backend {
	case "sqlite3":
		players, err = readPlayersSQLite(filepath.Join(w.Path, "players.sqlite"), "")
	case "files":
		players, err = readPlayersFiles(filepath.Join(w.Path, "players"))
	default:
		return nil, nil, UnsupportedBackendError{Kind: "player", Backend: backend}
	}
	if err != nil {
		return nil, nil, err
	}

	authMap, authWarn := ReadAuth(w)
	for i := range players {
		if info, ok := authMap[players[i].Name]; ok {
			players[i].LastLogin = info.LastLogin
			players[i].Privileges = info.Privileges
		}
	}

	slices.SortFunc(players, func(a, b Player) int { return cmp.Compare(a.Name, b.Name) })
	return players, authWarn, nil
}

func ReadPlayer(w World, name string) (Player, bool, error, error) {
	backend := w.EffectivePlayerBackend()
	var players []Player
	var err error

	switch backend {
	case "sqlite3":
		players, err = readPlayersSQLite(filepath.Join(w.Path, "players.sqlite"), name)
	case "files":
		all, rerr := readPlayersFiles(filepath.Join(w.Path, "players"))
		err = rerr
		if err == nil {
			for _, p := range all {
				if p.Name == name {
					players = []Player{p}
					break
				}
			}
		}
	default:
		return Player{}, false, nil, UnsupportedBackendError{Kind: "player", Backend: backend}
	}
	if err != nil {
		return Player{}, false, nil, err
	}
	if len(players) == 0 {
		return Player{}, false, nil, nil
	}

	p := players[0]
	authMap, authWarn := ReadAuth(w)
	if info, ok := authMap[p.Name]; ok {
		p.LastLogin = info.LastLogin
		p.Privileges = info.Privileges
	}
	return p, true, authWarn, nil
}

func listPlayersSQLite(path string) ([]PlayerSummary, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "player")
	if err != nil || !ok {
		return nil, err
	}

	rows, err := db.Query(`SELECT name, posX, posY, posZ, hp, breath,
		COALESCE(CAST(creation_date AS TEXT), ''),
		COALESCE(CAST(modification_date AS TEXT), '')
		FROM player ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PlayerSummary
	for rows.Next() {
		var p PlayerSummary
		if err := rows.Scan(&p.Name, &p.Pos.X, &p.Pos.Y, &p.Pos.Z, &p.HP, &p.Breath, &p.CreationDate, &p.ModificationDate); err != nil {
			return nil, err
		}
		p.Pos.X /= bsPerNode
		p.Pos.Y /= bsPerNode
		p.Pos.Z /= bsPerNode
		out = append(out, p)
	}
	return out, rows.Err()
}

func readPlayersSQLite(path, filterName string) ([]Player, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "player")
	if err != nil || !ok {
		return nil, err
	}

	var rows *sql.Rows
	if filterName != "" {
		rows, err = db.Query(`SELECT name, pitch, yaw, posX, posY, posZ, hp, breath,
			COALESCE(CAST(creation_date AS TEXT), ''),
			COALESCE(CAST(modification_date AS TEXT), '')
			FROM player WHERE name = ?`, filterName)
	} else {
		rows, err = db.Query(`SELECT name, pitch, yaw, posX, posY, posZ, hp, breath,
			COALESCE(CAST(creation_date AS TEXT), ''),
			COALESCE(CAST(modification_date AS TEXT), '')
			FROM player ORDER BY name`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var players []Player
	byName := make(map[string]int)
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.Name, &p.Pitch, &p.Yaw, &p.Pos.X, &p.Pos.Y, &p.Pos.Z, &p.HP, &p.Breath, &p.CreationDate, &p.ModificationDate); err != nil {
			return nil, err
		}
		p.Pos.X /= bsPerNode
		p.Pos.Y /= bsPerNode
		p.Pos.Z /= bsPerNode
		byName[p.Name] = len(players)
		players = append(players, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(players) == 0 {
		return nil, nil
	}

	if err := loadPlayerMetadataSQLite(db, players, byName, filterName); err != nil {
		return nil, err
	}
	if err := loadPlayerInventoriesSQLite(db, players, byName, filterName); err != nil {
		return nil, err
	}
	return players, nil
}

func loadPlayerMetadataSQLite(db *sql.DB, players []Player, byName map[string]int, filterName string) error {
	ok, err := sqliteTableExists(db, "player_metadata")
	if err != nil || !ok {
		return err
	}

	var rows *sql.Rows
	if filterName != "" {
		rows, err = db.Query(`SELECT player, metadata, value FROM player_metadata WHERE player = ? ORDER BY metadata`, filterName)
	} else {
		rows, err = db.Query(`SELECT player, metadata, value FROM player_metadata ORDER BY player, metadata`)
	}
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var name, key, val string
		if err := rows.Scan(&name, &key, &val); err != nil {
			return err
		}
		idx, ok := byName[name]
		if !ok {
			continue
		}
		if players[idx].Metadata == nil {
			players[idx].Metadata = make(map[string]string)
		}
		players[idx].Metadata[key] = val
	}
	return rows.Err()
}

func loadPlayerInventoriesSQLite(db *sql.DB, players []Player, byName map[string]int, filterName string) error {
	ok, err := sqliteTableExists(db, "player_inventories")
	if err != nil || !ok {
		return err
	}

	type invKey struct {
		player string
		invID  int
	}
	invIndex := make(map[invKey]int)

	var rows *sql.Rows
	if filterName != "" {
		rows, err = db.Query(`SELECT player, inv_id, inv_width, inv_name, inv_size FROM player_inventories WHERE player = ? ORDER BY inv_id`, filterName)
	} else {
		rows, err = db.Query(`SELECT player, inv_id, inv_width, inv_name, inv_size FROM player_inventories ORDER BY player, inv_id`)
	}
	if err != nil {
		return err
	}
	for rows.Next() {
		var name, invName string
		var invID, width, size int
		if err := rows.Scan(&name, &invID, &width, &invName, &size); err != nil {
			rows.Close()
			return err
		}
		pIdx, ok := byName[name]
		if !ok {
			continue
		}
		invIndex[invKey{name, invID}] = len(players[pIdx].Inventories)
		players[pIdx].Inventories = append(players[pIdx].Inventories, PlayerInventory{
			Name:  invName,
			Width: width,
			Size:  size,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	itemsOK, err := sqliteTableExists(db, "player_inventory_items")
	if err != nil || !itemsOK {
		return err
	}

	var itemRows *sql.Rows
	if filterName != "" {
		itemRows, err = db.Query(`SELECT player, inv_id, slot_id, item FROM player_inventory_items WHERE player = ? AND item != '' ORDER BY inv_id, slot_id`, filterName)
	} else {
		itemRows, err = db.Query(`SELECT player, inv_id, slot_id, item FROM player_inventory_items WHERE item != '' ORDER BY player, inv_id, slot_id`)
	}
	if err != nil {
		return err
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var name, item string
		var invID, slotID int
		if err := itemRows.Scan(&name, &invID, &slotID, &item); err != nil {
			return err
		}
		pIdx, ok := byName[name]
		if !ok {
			continue
		}
		iIdx, ok := invIndex[invKey{name, invID}]
		if !ok {
			continue
		}
		players[pIdx].Inventories[iIdx].Items = append(players[pIdx].Inventories[iIdx].Items, InventoryItem{
			Slot: slotID,
			Item: item,
		})
	}
	return itemRows.Err()
}

func readPlayersFiles(dir string) ([]Player, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var players []Player
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		p, ok := parseLegacyPlayerFile(data)
		if !ok {
			continue
		}
		if p.Name == "" {
			p.Name = e.Name()
		}
		players = append(players, p)
	}
	return players, nil
}

func parseLegacyPlayerFile(data []byte) (Player, bool) {
	const endMarker = "PlayerArgsEnd"

	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var headerBuf strings.Builder
	foundEnd := false
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == endMarker {
			foundEnd = true
			break
		}
		headerBuf.WriteString(line)
		headerBuf.WriteByte('\n')
	}
	if !foundEnd {
		return Player{}, false
	}

	args := util.ParseConfFile([]byte(headerBuf.String()))
	p := Player{
		Name: args["name"],
		HP:   20,
	}
	if v, ok := args["hp"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			p.HP = n
		}
	}
	if v, ok := args["breath"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			p.Breath = n
		}
	}
	if v, ok := args["pitch"]; ok {
		p.Pitch, _ = strconv.ParseFloat(v, 64)
	}
	if v, ok := args["yaw"]; ok {
		p.Yaw, _ = strconv.ParseFloat(v, 64)
	}
	if v, ok := args["position"]; ok {
		p.Pos = parseLegacyVec3(v)
		p.Pos.X /= bsPerNode
		p.Pos.Y /= bsPerNode
		p.Pos.Z /= bsPerNode
	}
	if raw, ok := args["extended_attributes"]; ok && raw != "" {
		var attrs map[string]any
		if json.Unmarshal([]byte(raw), &attrs) == nil && len(attrs) > 0 {
			p.Metadata = make(map[string]string, len(attrs))
			for k, v := range attrs {
				p.Metadata[k] = fmt.Sprint(v)
			}
		}
	}

	p.Inventories = parseLegacyInventories(scanner)
	return p, true
}

func parseLegacyVec3(s string) Vec3 {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "(")
	s = strings.TrimSuffix(s, ")")
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return Vec3{}
	}
	x, _ := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	y, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	z, _ := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	return Vec3{X: x, Y: y, Z: z}
}

func parseLegacyInventories(scanner *bufio.Scanner) []PlayerInventory {
	var invs []PlayerInventory
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "EndInventory" || line == "end" {
			break
		}
		if !strings.HasPrefix(line, "List ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		size, _ := strconv.Atoi(fields[2])
		inv := PlayerInventory{
			Name: fields[1],
			Size: size,
		}
		slot := 0
		for scanner.Scan() {
			iline := strings.TrimRight(scanner.Text(), "\r")
			if iline == "EndInventoryList" || iline == "end" {
				break
			}
			switch {
			case strings.HasPrefix(iline, "Width "):
				inv.Width, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(iline, "Width ")))
			case strings.HasPrefix(iline, "Item "):
				item := strings.TrimPrefix(iline, "Item ")
				if item != "" {
					inv.Items = append(inv.Items, InventoryItem{Slot: slot, Item: item})
				}
				slot++
			case iline == "Empty" || iline == "Keep":
				slot++
			}
		}
		invs = append(invs, inv)
	}
	return invs
}

func ListModStorageMods(w World) ([]ModStorageMod, error) {
	backend := w.EffectiveModStorageBackend()
	switch backend {
	case "sqlite3":
		return listModStorageModsSQLite(filepath.Join(w.Path, "mod_storage.sqlite"))
	case "files":
		return listModStorageModsFiles(filepath.Join(w.Path, "mod_storage"))
	default:
		return nil, UnsupportedBackendError{Kind: "mod_storage", Backend: backend}
	}
}

func ReadModStorage(w World, modname string) ([]ModStorageEntry, error) {
	backend := w.EffectiveModStorageBackend()
	switch backend {
	case "sqlite3":
		return readModStorageSQLite(filepath.Join(w.Path, "mod_storage.sqlite"), modname)
	case "files":
		if modname == "" || modname == "." || modname == ".." || strings.ContainsAny(modname, `/\`) {
			return nil, nil
		}
		return readModStorageFile(filepath.Join(w.Path, "mod_storage", modname))
	default:
		return nil, UnsupportedBackendError{Kind: "mod_storage", Backend: backend}
	}
}

func ReadAllModStorage(w World) (map[string][]ModStorageEntry, error) {
	backend := w.EffectiveModStorageBackend()
	switch backend {
	case "sqlite3":
		return readAllModStorageSQLite(filepath.Join(w.Path, "mod_storage.sqlite"))
	case "files":
		return readAllModStorageFiles(filepath.Join(w.Path, "mod_storage"))
	default:
		return nil, UnsupportedBackendError{Kind: "mod_storage", Backend: backend}
	}
}

func listModStorageModsSQLite(path string) ([]ModStorageMod, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "entries")
	if err != nil || !ok {
		return nil, err
	}

	rows, err := db.Query(`SELECT modname, COUNT(*) FROM entries GROUP BY modname ORDER BY modname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ModStorageMod
	for rows.Next() {
		var m ModStorageMod
		if err := rows.Scan(&m.Name, &m.EntryCount); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func readModStorageSQLite(path, modname string) ([]ModStorageEntry, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "entries")
	if err != nil || !ok {
		return nil, err
	}

	rows, err := db.Query(`SELECT key, value FROM entries WHERE modname = ? ORDER BY key`, modname)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ModStorageEntry
	for rows.Next() {
		var k, v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out = append(out, ModStorageEntry{
			Key:   slices.Clone(k),
			Value: slices.Clone(v),
		})
	}
	return out, rows.Err()
}

func readAllModStorageSQLite(path string) (map[string][]ModStorageEntry, error) {
	db, err := openSQLiteReadOnly(path)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	ok, err := sqliteTableExists(db, "entries")
	if err != nil || !ok {
		return nil, err
	}

	rows, err := db.Query(`SELECT modname, key, value FROM entries ORDER BY modname, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string][]ModStorageEntry)
	for rows.Next() {
		var modname string
		var k, v []byte
		if err := rows.Scan(&modname, &k, &v); err != nil {
			return nil, err
		}
		out[modname] = append(out[modname], ModStorageEntry{
			Key:   slices.Clone(k),
			Value: slices.Clone(v),
		})
	}
	return out, rows.Err()
}

func listModStorageModsFiles(dir string) ([]ModStorageMod, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var out []ModStorageMod
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		items, err := readModStorageFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, ModStorageMod{
			Name:       e.Name(),
			EntryCount: len(items),
		})
	}
	slices.SortFunc(out, func(a, b ModStorageMod) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func readModStorageFile(path string) ([]ModStorageEntry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var raw map[string]any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	out := make([]ModStorageEntry, 0, len(raw))
	for k, v := range raw {
		out = append(out, ModStorageEntry{
			Key:   []byte(k),
			Value: []byte(jsonValueString(v)),
		})
	}
	slices.SortFunc(out, func(a, b ModStorageEntry) int { return cmp.Compare(string(a.Key), string(b.Key)) })
	return out, nil
}

func jsonValueString(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case json.Number:
		return val.String()
	default:
		return fmt.Sprint(val)
	}
}

func readAllModStorageFiles(dir string) (map[string][]ModStorageEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	out := make(map[string][]ModStorageEntry)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		items, err := readModStorageFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out[e.Name()] = items
	}
	return out, nil
}
