package qr2

import (
	"net"
	"testing"
	"time"
	"wwfc/filter"
)

func TestSecondaryIndexesConsistency(t *testing.T) {
	defer resetQR2State()()

	addr := &net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 27900}
	lookup := makeLookupAddrUDP(addr)

	s := &Session{
		SessionID:     1,
		SearchID:      1,
		Addr:          *addr,
		Authenticated: true,
		LastKeepAlive: time.Now().UTC().Unix(),
		Data: map[string]string{
			"gamename":    "mariokartwii",
			"rk":          "vs_3",
			"dwc_pid":     "42",
			"+deviceauth": "1",
		},
	}
	sessions[lookup] = s
	sessionBySearchID[1] = s
	s.publishClone()
	indexSession(lookup, s)
	rebuildSnapshot()

	// Normalized rk='vs' should match 'vs_3'.
	tree, err := filter.Parse(`rk = 'vs' and dwc_pid = 42`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := FilterSessionServersIndexed("mariokartwii", "vs", func(data map[string]string) bool {
		return filter.EvalFast(tree, data, "mariokartwii") != 0
	})
	if err != nil || len(res) != 1 {
		t.Fatalf("expected 1 match for rk=vs, got %d (err=%v)", len(res), err)
	}

	// Exact PID self-lookup should hit O(1) index.
	self, exact := FilterSelfLookupServers("mariokartwii", "42", "0")
	if !exact || len(self) != 1 {
		t.Fatalf("expected exact self-lookup match, got exact=%v len=%d", exact, len(self))
	}

	// Re-index on rk change via unindex/index.
	unindexSession(lookup, s)
	s.beginDataWrite()
	s.Data["rk"] = "bt_1"
	s.commitDataWrite()
	indexSession(lookup, s)
	rebuildSnapshot()

	resVS, _ := FilterSessionServersIndexed("mariokartwii", "vs", func(data map[string]string) bool { return true })
	resBT, _ := FilterSessionServersIndexed("mariokartwii", "bt", func(data map[string]string) bool { return true })
	if len(resVS) != 0 || len(resBT) != 1 {
		t.Fatalf("after re-index expected vs=0 bt=1, got vs=%d bt=%d", len(resVS), len(resBT))
	}

	// Unindex on removal leaves all maps empty.
	unindexSession(lookup, s)
	delete(sessions, lookup)
	delete(sessionBySearchID, 1)
	if len(sessionsByGame) != 0 || len(sessionsByGameRK) != 0 || len(sessionsByGamePID) != 0 {
		t.Fatalf("expected empty indexes after removal: game=%d rk=%d pid=%d",
			len(sessionsByGame), len(sessionsByGameRK), len(sessionsByGamePID))
	}
}
