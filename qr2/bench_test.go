package qr2

import (
	"fmt"
	"net"
	"testing"
	"wwfc/filter"
)

func resetQR2State() func() {
	origSessions, origSearch, origGroups := sessions, sessionBySearchID, groups
	origByGame, origByGameRK, origByGamePID := sessionsByGame, sessionsByGameRK, sessionsByGamePID
	origSnap := currentSnap.Load()
	sessions = map[uint64]*Session{}
	sessionBySearchID = map[uint64]*Session{}
	sessionsByGame = map[string]map[uint64]*Session{}
	sessionsByGameRK = map[gameRKKey]map[uint64]*Session{}
	sessionsByGamePID = map[gameRKKey]*Session{}
	groups = map[string]*Group{}
	return func() {
		sessions, sessionBySearchID, groups = origSessions, origSearch, origGroups
		sessionsByGame, sessionsByGameRK, sessionsByGamePID = origByGame, origByGameRK, origByGamePID
		currentSnap.Store(origSnap)
	}
}

func setupSessions(total, numGroups int, mkwSplit bool) func() {
	restore := resetQR2State()
	for i := 1; i <= total; i++ {
		game, rk := "mariokartwii", "vs_1"
		if mkwSplit {
			switch {
			case i%10 < 5:
				game, rk = "smashbrawlwii", ""
			case i%10 == 6:
				rk = "bt_2"
			case i%10 != 5:
				rk = "priv_room"
			}
		} else if i%2 == 0 {
			game, rk = "smashbrawlwii", ""
		} else if i%4 == 3 {
			rk = "bt_2"
		}
		idStr := fmt.Sprint(i)
		s := &Session{
			SessionID:     uint32(i),
			SearchID:      uint64(i),
			Addr:          net.UDPAddr{IP: net.IPv4(10, 0, byte(i/256), byte(i%256)), Port: 27900},
			Authenticated: true,
			LastKeepAlive: 1<<62 - 1,
			Data: map[string]string{
				"gamename": game, "dwc_pid": idStr, "dwc_mver": "90", "dwc_mtype": "0",
				"dwc_hoststate": "2", "dwc_suspend": "0", "maxplayers": "11", "numplayers": "5",
				"rk": rk, "ev": "5000", "p": "0", "+deviceauth": "1", "+searchid": idStr,
			},
		}
		sessions[uint64(i)] = s
		sessionBySearchID[uint64(i)] = s
		s.publishClone()
		indexSession(uint64(i), s)
	}
	for i := 0; i < numGroups; i++ {
		gn := fmt.Sprintf("GRP%03d", i)
		groups[gn] = &Group{GroupName: gn, GameName: "mariokartwii"}
	}
	rebuildSnapshot()
	return restore
}

func BenchmarkMutexLockUnlock(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mutex.RLock()
		mutex.RUnlock()
	}
}

func BenchmarkGetSessionServers500(b *testing.B) {
	defer setupSessions(500, 50, false)()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = GetSessionServers()
	}
}

func BenchmarkFilterSessionServers500(b *testing.B) {
	defer setupSessions(500, 50, false)()

	tree, err := filter.Parse(`dwc_mver = 90 and dwc_pid != 43 and maxplayers = 11 and numplayers < 11 and dwc_mtype = 0 and dwc_hoststate = 2 and dwc_suspend = 0 and (rk = 'vs' and ev >= 4250 and ev <= 5750 and p = 0)`)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = FilterSessionServersIndexed("mariokartwii", "vs", func(server map[string]string) bool {
			return filter.EvalFast(tree, server, "mariokartwii") != 0
		})
	}
}

func BenchmarkFilterSessionServers5000FullScan(b *testing.B) {
	defer setupSessions(5000, 0, true)()

	tree, err := filter.Parse(`dwc_mver = 90 and dwc_pid = 1235 and maxplayers = 11 and rk = 'vs'`)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = FilterSessionServers(func(server map[string]string) bool {
				if server["gamename"] != "mariokartwii" || server["+deviceauth"] != "1" {
					return false
				}
				return filter.EvalFast(tree, server, "mariokartwii") != 0
			})
		}
	})
}

func BenchmarkFilterSessionServers5000Indexed(b *testing.B) {
	defer setupSessions(5000, 0, true)()

	tree, err := filter.Parse(`dwc_mver = 90 and dwc_pid = 1235 and maxplayers = 11 and rk = 'vs'`)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = FilterSessionServersIndexed("mariokartwii", "vs", func(server map[string]string) bool {
				if server["+deviceauth"] != "1" {
					return false
				}
				return filter.EvalFast(tree, server, "mariokartwii") != 0
			})
		}
	})
}

func BenchmarkSelfLookup5000Indexed(b *testing.B) {
	defer setupSessions(5000, 0, true)()

	b.ResetTimer()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = FilterSelfLookupServers("mariokartwii", "1235", "167772161")
		}
	})
}

func BenchmarkComputeStats500(b *testing.B) {
	defer setupSessions(500, 50, false)()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ComputeStats(nil)
	}
}
