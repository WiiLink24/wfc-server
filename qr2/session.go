package qr2

import (
	"encoding/gob"
	"maps"
	"math/rand"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"wwfc/common"
	"wwfc/filter"
	"wwfc/logging"

	"github.com/linkdata/deadlock"
	"github.com/logrusorgru/aurora/v3"
	"gvisor.dev/gvisor/pkg/sleep"
)

const (
	ClientLittleEndian = 0
	ClientBigEndian    = 1
	ClientNoEndian     = 2
)

type Session struct {
	SessionID       uint32
	SearchID        uint64
	Addr            net.UDPAddr
	Challenge       string
	Authenticated   bool
	login           *LoginInfo
	ExploitReceived bool
	LastKeepAlive   int64
	Endianness      byte // Some fields depend on the client's endianness
	Data            map[string]string
	PacketCount     uint32
	Reservation     common.MatchCommandData
	ReservationID   uint64
	messageMutex    *deadlock.Mutex
	messageAckWaker *sleep.Waker
	groupPointer    *Group
	GroupName       string

	// Secondary index tracking (owned by qr2 mutex).
	lookupAddr  uint64
	indexedGame string
	indexedRK   string
	indexedPID  string

	// Lock-free published read snapshot (NEVER mutate a map stored in pub.data).
	pub *sessionPub
}

type sessionPub struct {
	hot        atomic.Pointer[filter.HotFields]
	auth       atomic.Bool
	keepAlive  atomic.Int64
	friendCode atomic.Pointer[string]
	hasMii     atomic.Bool
}

type gameRKKey struct {
	game string
	rk   string
}

type qr2Snapshot struct {
	all       []*Session
	byGame    map[string][]*Session
	byGameRK  map[gameRKKey][]*Session
	byGamePID map[gameRKKey]*Session
}

var (
	sessions          = map[uint64]*Session{}
	sessionBySearchID = map[uint64]*Session{}
	sessionsByGame    = map[string]map[uint64]*Session{}
	sessionsByGameRK  = map[gameRKKey]map[uint64]*Session{}
	sessionsByGamePID = map[gameRKKey]*Session{}
	currentSnap       atomic.Pointer[qr2Snapshot]
	snapDirty         atomic.Bool
	snapWake          = make(chan struct{}, 1)
	snapLoopOnce      sync.Once
	mutex             = deadlock.RWMutex{}
)

func startSnapshotLoop() {
	snapLoopOnce.Do(func() {
		go func() {
			for range snapWake {
				// Coalesce bursts of creates/removes/reindexes into a single rebuild.
				time.Sleep(2 * time.Millisecond)
				if snapDirty.Swap(false) {
					mutex.RLock()
					rebuildSnapshot()
					mutex.RUnlock()
				}
			}
		}()
	})
}

func markSnapshotDirty() {
	snapDirty.Store(true)
	startSnapshotLoop()
	select {
	case snapWake <- struct{}{}:
	default:
	}
}

func (s *Session) ensurePub() *sessionPub {
	if s.pub == nil {
		s.pub = &sessionPub{}
	}
	return s.pub
}

// publishMapWithHot stores an immutable map snapshot and precomputed HotFields without copying.
func (s *Session) publishMapWithHot(m map[string]string, hf *filter.HotFields) {
	p := s.ensurePub()
	p.hot.Store(hf)
	p.hasMii.Store(m["+mii0"] != "")
	if pidStr := m["dwc_pid"]; pidStr != "" && p.friendCode.Load() == nil {
		if fcGame := m["+fcgameid"]; len(fcGame) == 4 {
			if pid, err := strconv.ParseUint(pidStr, 10, 32); err == nil {
				fc := common.CalcFriendCodeString(uint32(pid), fcGame)
				p.friendCode.Store(&fc)
			}
		}
	}
}

// publishMap stores an immutable map snapshot without copying.
// The caller MUST NOT mutate m after calling publishMap.
func (s *Session) publishMap(m map[string]string) {
	s.publishMapWithHot(m, filter.FillHotFields(m))
}

// publishClone clones s.Data into a new immutable snapshot for lock-free readers.
func (s *Session) publishClone() {
	p := s.ensurePub()
	s.publishMap(maps.Clone(s.Data))
	p.auth.Store(s.Authenticated)
	p.keepAlive.Store(s.LastKeepAlive)
}

// beginDataWrite replaces s.Data with a fresh clone so concurrent lock-free readers
// holding a previous pubData pointer never race with in-place writes.
func (s *Session) beginDataWrite() {
	if s.Data == nil {
		s.Data = make(map[string]string)
		return
	}
	s.Data = maps.Clone(s.Data)
}

// commitDataWrite publishes s.Data as immutable (caller must stop mutating s.Data).
func (s *Session) commitDataWrite() {
	s.publishMap(s.Data)
}

func flattenBuckets[K comparable](src map[K]map[uint64]*Session) map[K][]*Session {
	dst := make(map[K][]*Session, len(src))
	for k, m := range src {
		sl := make([]*Session, 0, len(m))
		for _, s := range m {
			sl = append(sl, s)
		}
		dst[k] = sl
	}
	return dst
}

func (snap *qr2Snapshot) bucket(queryGame, rk string) []*Session {
	if queryGame != "" && rk != "" {
		if queryGame == "mariokartwii" {
			rk = common.NormalizeMKWRK(rk)
		}
		return snap.byGameRK[gameRKKey{game: queryGame, rk: rk}]
	}
	if queryGame != "" {
		return snap.byGame[queryGame]
	}
	return snap.all
}

func (s *Session) isLive(cutoff int64) bool {
	return s.pub != nil && s.pub.keepAlive.Load() >= cutoff && s.pub.auth.Load()
}

// rebuildSnapshot constructs a fresh immutable RCU snapshot of all indexes.
// Expects mutex to be read- or write-locked.
func rebuildSnapshot() {
	all := make([]*Session, 0, len(sessions))
	for _, s := range sessions {
		all = append(all, s)
	}
	currentSnap.Store(&qr2Snapshot{
		all:       all,
		byGame:    flattenBuckets(sessionsByGame),
		byGameRK:  flattenBuckets(sessionsByGameRK),
		byGamePID: maps.Clone(sessionsByGamePID),
	})
}

func indexSession(addr uint64, s *Session) {
	game := s.Data["gamename"]
	rk := s.Data["rk"]
	if game == "mariokartwii" {
		rk = common.NormalizeMKWRK(rk)
	}
	pid := s.Data["dwc_pid"]

	s.lookupAddr = addr
	s.indexedGame = game
	s.indexedRK = rk
	s.indexedPID = pid

	if game != "" {
		gMap := sessionsByGame[game]
		if gMap == nil {
			gMap = make(map[uint64]*Session)
			sessionsByGame[game] = gMap
		}
		gMap[addr] = s

		if rk != "" {
			rkKey := gameRKKey{game: game, rk: rk}
			rMap := sessionsByGameRK[rkKey]
			if rMap == nil {
				rMap = make(map[uint64]*Session)
				sessionsByGameRK[rkKey] = rMap
			}
			rMap[addr] = s
		}

		if pid != "" {
			sessionsByGamePID[gameRKKey{game: game, rk: pid}] = s
		}
	}
}

func unindexSession(addr uint64, s *Session) {
	game := s.indexedGame
	if game == "" {
		return
	}
	if gMap := sessionsByGame[game]; gMap != nil {
		delete(gMap, addr)
		if len(gMap) == 0 {
			delete(sessionsByGame, game)
		}
	}
	if s.indexedRK != "" {
		rkKey := gameRKKey{game: game, rk: s.indexedRK}
		if rMap := sessionsByGameRK[rkKey]; rMap != nil {
			delete(rMap, addr)
			if len(rMap) == 0 {
				delete(sessionsByGameRK, rkKey)
			}
		}
	}
	if s.indexedPID != "" {
		pidKey := gameRKKey{game: game, rk: s.indexedPID}
		if sessionsByGamePID[pidKey] == s {
			delete(sessionsByGamePID, pidKey)
		}
	}
	s.indexedGame = ""
	s.indexedRK = ""
	s.indexedPID = ""
}

func sweepUnreachableLoop(stop <-chan struct{}) {
	defer waitGroup.Done()
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			cutoff := now.UTC().Unix() - 3600
			mutex.Lock()
			var unreachable []uint64
			for addr, s := range sessions {
				if s.LastKeepAlive < cutoff {
					unreachable = append(unreachable, addr)
				}
			}
			for _, addr := range unreachable {
				logging.Notice("QR2", "Removing unreachable session", aurora.BrightCyan(sessions[addr].Addr.String()))
				removeSessionNoSnap(addr)
			}
			if len(unreachable) > 0 {
				markSnapshotDirty()
			}
			mutex.Unlock()
		}
	}
}

func removeSessionNoSnap(addr uint64) {
	session := sessions[addr]
	if session == nil {
		return
	}

	session.messageAckWaker.Assert()

	if session.groupPointer != nil {
		session.removeFromGroup()
	}

	if session.login != nil {
		session.login.session = nil
		session.login = nil
	}

	unindexSession(addr, session)

	// Delete search ID lookup
	delete(sessionBySearchID, session.SearchID)

	delete(sessions, addr)
}

// Remove a session. Expects the global mutex to already be write-locked.
func removeSession(addr uint64) {
	removeSessionNoSnap(addr)
	markSnapshotDirty()
}

// Remove session from group. Expects the global mutex to already be locked.
func (session *Session) removeFromGroup() {
	if session.groupPointer == nil {
		return
	}

	delete(session.groupPointer.players, session)

	if len(session.groupPointer.players) == 0 {
		logging.Notice("QR2", "Deleting group", aurora.Cyan(session.groupPointer.GroupName))
		delete(groups, session.groupPointer.GroupName)
		logging.Event(
			"group_deleted",
			map[string]any{
				"dwc_group_id": session.groupPointer.GroupID,
				"group_name":   session.groupPointer.GroupName,
			},
		)
	} else if session.groupPointer.server == session {
		logging.Notice("QR2", "Server down in group", aurora.Cyan(session.groupPointer.GroupName))
		session.groupPointer.findNewServer()
	}

	for player := range session.groupPointer.players {
		player.beginDataWrite()
		delete(player.Data, "+conn_"+session.Data["+joinindex"])
		player.commitDataWrite()
	}

	session.beginDataWrite()
	for field := range session.Data {
		if strings.HasPrefix(field, "+conn_") {
			delete(session.Data, field)
		}
	}

	delete(session.Data, "+localplayers")
	delete(session.Data, "+aid")
	session.commitDataWrite()

	logging.Event(
		"group_left",
		map[string]any{
			"dwc_group_id": session.groupPointer.GroupID,
			"group_name":   session.groupPointer.GroupName,
			"profile_id":   session.Data["dwc_pid"],
		},
	)

	session.groupPointer = nil
	session.GroupName = ""
}

// Update session data, creating the session if it doesn't exist. Returns a copy of the session data.
func setSessionData(moduleName string, addr *net.UDPAddr, sessionId uint32, payload map[string]string) (Session, bool) {
	newPID, newPIDValid := payload["dwc_pid"]
	delete(payload, "dwc_pid")

	// Pre-parse hot fields before acquiring the write lock.
	hf := filter.FillHotFields(payload)
	lookupAddr := makeLookupAddrUDP(addr)

	// Moving into performing operations on the session data, so lock the mutex
	mutex.Lock()
	defer mutex.Unlock()
	session, sessionExists := sessions[lookupAddr]

	if sessionExists && (!session.Addr.IP.Equal(addr.IP) || session.Addr.Port != addr.Port) {
		logging.Error(moduleName, "Session IP mismatch")
		return Session{}, false
	}

	if !sessionExists {
		session = &Session{
			SessionID:       sessionId,
			Addr:            *addr,
			Challenge:       "",
			Authenticated:   false,
			LastKeepAlive:   time.Now().UTC().Unix(),
			Endianness:      ClientNoEndian,
			Data:            payload,
			PacketCount:     0,
			Reservation:     common.MatchCommandData{},
			ReservationID:   0,
			messageMutex:    &deadlock.Mutex{},
			messageAckWaker: &sleep.Waker{},
		}
	}

	if newPIDValid && !session.setProfileID(moduleName, newPID, "") {
		return Session{}, false
	}

	if !sessionExists {
		logging.Info(moduleName, "Creating session", aurora.Cyan(sessionId).String())

		// Set search ID
		for {
			searchID := uint64(rand.Int63n((1<<24)-1) + 1)
			if _, exists := sessionBySearchID[searchID]; !exists {
				session.SearchID = searchID
				session.Data["+searchid"] = strconv.FormatUint(searchID, 10)
				sessionBySearchID[searchID] = session
				break
			}
		}

		sessions[lookupAddr] = session
		p := session.ensurePub()
		p.auth.Store(session.Authenticated)
		p.keepAlive.Store(session.LastKeepAlive)
		hf.Data = session.Data
		hf.DWCPID = session.Data["dwc_pid"]
		hf.DeviceAuth = session.Data["+deviceauth"] == "1"
		hf.HasJoinIndex = session.Data["+joinindex"] != ""
		session.publishMapWithHot(session.Data, hf)
		indexSession(lookupAddr, session)
		if currentSnap.Load() == nil {
			rebuildSnapshot()
		} else {
			markSnapshotDirty()
		}
		return *session, true
	}

	// Save certain fields
	for k, v := range session.Data {
		if k[0] == '+' || k == "dwc_pid" {
			payload[k] = v
		}
	}

	// Update secondary indexes only if indexed keys changed.
	newGame := payload["gamename"]
	newRK := payload["rk"]
	if newGame == "mariokartwii" {
		newRK = common.NormalizeMKWRK(newRK)
	}
	newPIDKey := payload["dwc_pid"]
	indexChanged := newGame != session.indexedGame || newRK != session.indexedRK || newPIDKey != session.indexedPID
	if indexChanged {
		unindexSession(lookupAddr, session)
	}

	now := time.Now().UTC().Unix()
	session.Data = payload
	session.LastKeepAlive = now
	session.SessionID = sessionId
	session.ensurePub().keepAlive.Store(now)
	hf.DWCPID = newPIDKey
	hf.DeviceAuth = payload["+deviceauth"] == "1"
	hf.HasJoinIndex = payload["+joinindex"] != ""
	session.publishMapWithHot(payload, hf)

	if indexChanged {
		indexSession(lookupAddr, session)
		markSnapshotDirty()
	}
	return *session, true
}

// Set the session's profile ID if it doesn't already exists.
// Returns false if the profile ID is invalid.
// Expects the global mutex to already be locked.
func (session *Session) setProfileID(moduleName string, newPID string, gpcmIP string) bool {
	if oldPID, oldPIDValid := session.Data["dwc_pid"]; oldPIDValid && oldPID != "" {
		if newPID != oldPID {
			logging.Error(moduleName, "New dwc_pid mismatch: new:", aurora.Cyan(newPID), "old:", aurora.Cyan(oldPID))
			return false
		}

		return true
	}

	// Setting a new PID so validate it
	profileID, err := strconv.ParseUint(newPID, 10, 32)
	if err != nil || strconv.FormatUint(profileID, 10) != newPID {
		logging.Error(moduleName, "Invalid dwc_pid value:", aurora.Cyan(newPID))
		return false
	}

	// Check if the public IP matches the one used for the GPCM session
	var gpPublicIP string
	var loginInfo *LoginInfo
	var ok bool
	if loginInfo, ok = logins[uint32(profileID)]; ok {
		gpPublicIP = strings.Split(loginInfo.GPPublicIP, ":")[0]
	} else {
		logging.Error(moduleName, "Provided dwc_pid is not logged in:", aurora.Cyan(newPID))
		return false
	}

	// TODO: Some kind of authentication
	if gpcmIP != "" && gpcmIP != gpPublicIP {
		logging.Error(moduleName, "TCP public IP mismatch: SB:", aurora.Cyan(gpcmIP), "GP:", aurora.Cyan(gpPublicIP))
		return false
	}

	if ratingError := checkValidRating(moduleName, session.Data); ratingError != "ok" {
		profileId := loginInfo.ProfileID

		mutex.Unlock()
		gpErrorCallback(profileId, ratingError)
		mutex.Lock()
		return false
	}

	session.login = loginInfo

	// Constraint: only one session can exist with a given profile ID
	if loginInfo.session != nil {
		logging.Notice(moduleName, "Removing outdated session", aurora.BrightCyan(loginInfo.session.Addr.String()), "with PID", aurora.Cyan(newPID))
		removeSession(makeLookupAddr(loginInfo.session.Addr.String()))
	}

	loginInfo.session = session

	session.beginDataWrite()
	if loginInfo.DeviceAuthenticated {
		session.Data["+deviceauth"] = "1"
	} else {
		session.Data["+deviceauth"] = "0"
	}

	session.Data["+gppublicip"], _ = common.IPFormatToString(gpPublicIP)
	session.Data["+fcgameid"] = loginInfo.FriendKeyGame

	session.Data["dwc_pid"] = newPID
	session.commitDataWrite()
	if session.lookupAddr != 0 && session.indexedGame != "" {
		if session.indexedPID != "" {
			oldKey := gameRKKey{game: session.indexedGame, rk: session.indexedPID}
			if sessionsByGamePID[oldKey] == session {
				delete(sessionsByGamePID, oldKey)
			}
		}
		session.indexedPID = newPID
		sessionsByGamePID[gameRKKey{game: session.indexedGame, rk: newPID}] = session
		markSnapshotDirty()
	}
	logging.Notice(moduleName, "Opened session with PID", aurora.Cyan(newPID))

	return true
}

func makeLookupAddr(addr string) uint64 {
	ip, port := common.IPFormatToInt(addr)
	return (uint64(port) << 32) | uint64(uint32(ip))
}

func makeLookupAddrUDP(addr *net.UDPAddr) uint64 {
	ip4 := addr.IP.To4()
	if ip4 == nil {
		return makeLookupAddr(addr.String())
	}
	ip := (uint32(ip4[0]) << 24) | (uint32(ip4[1]) << 16) | (uint32(ip4[2]) << 8) | uint32(ip4[3])
	return (uint64(addr.Port) << 32) | uint64(ip)
}

// Get a copy of the list of servers (lock-free via RCU snapshot).
func GetSessionServers() []map[string]string {
	snap := currentSnap.Load()
	if snap == nil {
		return nil
	}
	cutoff := time.Now().UTC().Unix() - 60
	servers := make([]map[string]string, 0, len(snap.all))
	for _, s := range snap.all {
		if s.isLive(cutoff) {
			if h := s.pub.hot.Load(); h != nil {
				servers = append(servers, maps.Clone(h.Data))
			}
		}
	}
	return servers
}

// FilterSessionServers evaluates match on each live session without cloning non-matches.
func FilterSessionServers(match func(server map[string]string) bool) ([]map[string]string, error) {
	return FilterSessionServersIndexed("", "", match)
}

// VisitSessionHotIndexed calls visit with pre-extracted HotFields lock-free.
func VisitSessionHotIndexed(queryGame, rk string, visit func(h *filter.HotFields)) {
	snap := currentSnap.Load()
	if snap == nil {
		return
	}
	cutoff := time.Now().UTC().Unix() - 60
	for _, s := range snap.bucket(queryGame, rk) {
		if s.isLive(cutoff) {
			if h := s.pub.hot.Load(); h != nil {
				visit(h)
			}
		}
	}
}

// FilterSessionServersIndexed narrows the scan to the indexed (gamename, rk) bucket.
func FilterSessionServersIndexed(queryGame, rk string, match func(server map[string]string) bool) ([]map[string]string, error) {
	var servers []map[string]string
	VisitSessionHotIndexed(queryGame, rk, func(h *filter.HotFields) {
		if match(h.Data) {
			servers = append(servers, maps.Clone(h.Data))
		}
	})
	return servers, nil
}

// FilterSelfLookupServers performs a lock-free O(1) indexed self/PID lookup.
func FilterSelfLookupServers(queryGame, dwcPid, publicIP string) ([]map[string]string, bool) {
	snap := currentSnap.Load()
	if snap == nil {
		return nil, false
	}
	cutoff := time.Now().UTC().Unix() - 60
	if s := snap.byGamePID[gameRKKey{game: queryGame, rk: dwcPid}]; s != nil && s.isLive(cutoff) {
		if h := s.pub.hot.Load(); h != nil {
			return []map[string]string{maps.Clone(h.Data)}, true
		}
	}
	var filtered []map[string]string
	for _, s := range snap.byGame[queryGame] {
		if !s.isLive(cutoff) {
			continue
		}
		if h := s.pub.hot.Load(); h != nil {
			if _, ok := h.Data["dwc_pid"]; !ok && h.Data["publicip"] == publicIP {
				cp := maps.Clone(h.Data)
				cp["dwc_pid"], cp["dwc_mtype"], cp["dwc_mver"] = dwcPid, "0", "0"
				filtered = append(filtered, cp)
			}
		}
	}
	return filtered, false
}

type StatsCounts struct {
	OnlinePlayerCount int `json:"online"`
	ActivePlayerCount int `json:"active"`
	GroupCount        int `json:"groups"`
}

// ComputeStats calculates online, active, and group counts in a single lock-free scan.
func ComputeStats(games []string) map[string]StatsCounts {
	cutoff := time.Now().UTC().Unix() - 60
	stats := make(map[string]StatsCounts)
	var global StatsCounts

	if snap := currentSnap.Load(); snap != nil {
		for _, s := range snap.all {
			if !s.isLive(cutoff) {
				continue
			}
			h := s.pub.hot.Load()
			if h == nil {
				continue
			}
			global.OnlinePlayerCount++
			if h.HasJoinIndex {
				global.ActivePlayerCount++
			}
			if len(games) > 0 && !common.StringInSlice(h.GameName, games) {
				continue
			}
			gs := stats[h.GameName]
			gs.OnlinePlayerCount++
			if h.HasJoinIndex {
				gs.ActivePlayerCount++
			}
			stats[h.GameName] = gs
		}
	}

	mutex.RLock()
	for _, group := range groups {
		global.GroupCount++
		if gs, exists := stats[group.GameName]; exists && (len(games) == 0 || common.StringInSlice(group.GameName, games)) {
			gs.GroupCount++
			stats[group.GameName] = gs
		}
	}
	mutex.RUnlock()

	stats["global"] = global
	return stats
}

func GetSearchID(addr uint64) uint64 {
	mutex.RLock()
	defer mutex.RUnlock()

	if session := sessions[addr]; session != nil {
		return session.SearchID
	}

	return 0
}

// Save the sessions to a file. Expects the mutex to be locked.
func saveSessions() error {
	file, err := os.OpenFile("state/qr2_sessions.gob", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer func() {
		common.ShouldNotError(file.Close())
	}()

	encoder := gob.NewEncoder(file)
	return encoder.Encode(sessions)
}

// Load the sessions from a file. Expects the mutex to be locked.
func loadSessions() error {
	file, err := os.Open("state/qr2_sessions.gob")
	if err != nil {
		return err
	}
	defer func() {
		common.ShouldNotError(file.Close())
	}()

	decoder := gob.NewDecoder(file)
	err = decoder.Decode(&sessions)
	if err != nil {
		return err
	}

	for addr, session := range sessions {
		if session.SearchID != 0 {
			sessionBySearchID[session.SearchID] = session
		}

		session.messageMutex = &deadlock.Mutex{}
		session.messageAckWaker = &sleep.Waker{}
		session.groupPointer = nil
		session.login = nil
		session.publishClone()
		indexSession(addr, session)
	}
	rebuildSnapshot()

	return nil
}
