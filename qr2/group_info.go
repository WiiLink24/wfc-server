package qr2

import (
	"sort"
	"strconv"
	"time"
	"wwfc/common"
)

var (
	miiDataKeys [32]string
	miiNameKeys [32]string
)

func init() {
	for i := 0; i < 32; i++ {
		s := strconv.Itoa(i)
		miiDataKeys[i] = "+mii" + s
		miiNameKeys[i] = "+mii_name" + s
	}
}

type MiiInfo struct {
	MiiData string `json:"data"`
	MiiName string `json:"name"`
}

type PlayerInfo struct {
	Count      string `json:"count"`
	ProfileID  string `json:"pid"`
	InGameName string `json:"name"`
	ConnMap    string `json:"conn_map"`
	ConnFail   string `json:"conn_fail"`
	Suspend    string `json:"suspend"`

	// Mario Kart Wii-specific fields
	FriendCode string    `json:"fc,omitempty"`
	VersusELO  string    `json:"ev,omitempty"`
	BattleELO  string    `json:"eb,omitempty"`
	Mii        []MiiInfo `json:"mii,omitempty"`
}

type GroupInfo struct {
	GroupName   string    `json:"id"`
	GameName    string    `json:"game"`
	CreateTime  time.Time `json:"created"`
	MatchType   string    `json:"type"`
	Suspend     bool      `json:"suspend"`
	ServerIndex string    `json:"host,omitempty"`
	MKWRegion   string    `json:"rk,omitempty"`

	Players map[string]PlayerInfo `json:"players"`
	RaceInfo *RaceInfo            `json:"race,omitempty"`
}

type RaceInfo struct {
	RaceNumber    int `json:"num"`
	CourseID      int `json:"course"`
	EngineClassID int `json:"cc"`
}

// GetGroups returns a copy of all online rooms without cloning each player's raw Data map.
func GetGroups(gameNames []string, groupNames []string, sorted bool) []GroupInfo {
	mutex.RLock()
	groupsCopy := make([]GroupInfo, 0, len(groups))
	for _, group := range groups {
		if len(gameNames) > 0 && !common.StringInSlice(group.GameName, gameNames) {
			continue
		}

		if len(groupNames) > 0 && !common.StringInSlice(group.GroupName, groupNames) {
			continue
		}

		groupInfo := GroupInfo{
			GroupName:  group.GroupName,
			GameName:   group.GameName,
			CreateTime: group.CreateTime,
			Suspend:    true,
			Players:    make(map[string]PlayerInfo, len(group.players)),
		}

		switch group.MatchType {
		case "0", "1":
			groupInfo.MatchType = "anybody"
		case "2", "3":
			groupInfo.MatchType = "private"
		default:
			groupInfo.MatchType = "unknown"
		}

		if group.server != nil {
			groupInfo.ServerIndex = group.server.Data["+joinindex"]
		}

		if groupInfo.GameName == "mariokartwii" {
			groupInfo.MKWRegion = group.MKWRegion

			if group.MKWRaceNumber != 0 {
				groupInfo.RaceInfo = &RaceInfo{
					RaceNumber:    group.MKWRaceNumber,
					CourseID:      group.MKWCourseID,
					EngineClassID: group.MKWEngineClassID,
				}
			}
		}

		type joinEntry struct {
			idx int
			str string
		}
		var stackJoin [16]joinEntry
		sortedJoin := stackJoin[:0]
		for session := range group.players {
			d := session.Data
			ji := d["+joinindex"]
			if d["dwc_hoststate"] == "2" && d["dwc_suspend"] == "0" {
				groupInfo.Suspend = false
			}
			myIdx, _ := strconv.Atoi(ji)
			dup := false
			for _, e := range sortedJoin {
				if e.str == ji {
					dup = true
					break
				}
			}
			if !dup {
				sortedJoin = append(sortedJoin, joinEntry{idx: myIdx, str: ji})
			}
		}
		if len(sortedJoin) > 1 {
			// Insertion sort on tiny (<=12 player) stack slice: zero heap allocs.
			for i := 1; i < len(sortedJoin); i++ {
				cur := sortedJoin[i]
				j := i - 1
				for j >= 0 && sortedJoin[j].idx > cur.idx {
					sortedJoin[j+1] = sortedJoin[j]
					j--
				}
				sortedJoin[j+1] = cur
			}
		}

		isMKW := groupInfo.GameName == "mariokartwii"
		for session := range group.players {
			d := session.Data
			joinIndex := d["+joinindex"]
			playerInfo := PlayerInfo{
				Count:     d["+localplayers"],
				ProfileID: d["dwc_pid"],
				Suspend:   d["dwc_suspend"],
			}
			if login := session.login; login != nil {
				playerInfo.InGameName = login.InGameName
			}

			if p := session.pub; p != nil {
				if fc := p.friendCode.Load(); fc != nil {
					playerInfo.FriendCode = *fc
				}
			}
			if playerInfo.FriendCode == "" {
				if pid, err := strconv.ParseUint(playerInfo.ProfileID, 10, 32); err == nil {
					if fcGame := d["+fcgameid"]; len(fcGame) == 4 {
						playerInfo.FriendCode = common.CalcFriendCodeString(uint32(pid), fcGame)
					}
				}
			}

			if isMKW {
				playerInfo.VersusELO = d["ev"]
				playerInfo.BattleELO = d["eb"]
			}

			if session.pub == nil || session.pub.hasMii.Load() {
				for i := 0; i < 32; i++ {
					miiData := d[miiDataKeys[i]]
					if miiData == "" {
						continue
					}
					playerInfo.Mii = append(playerInfo.Mii, MiiInfo{
						MiiData: miiData,
						MiiName: d[miiNameKeys[i]],
					})
				}
			}

			var connBuf [32]byte
			cb := connBuf[:0]
			for _, entry := range sortedJoin {
				if entry.str == joinIndex {
					continue
				}
				if v := d["+conn_"+entry.str]; v == "" {
					cb = append(cb, '0')
				} else {
					cb = append(cb, v...)
				}
			}
			playerInfo.ConnMap = string(cb)

			if cf := d["+conn_fail"]; cf == "" {
				playerInfo.ConnFail = "0"
			} else {
				playerInfo.ConnFail = cf
			}

			groupInfo.Players[joinIndex] = playerInfo
		}

		groupsCopy = append(groupsCopy, groupInfo)
	}
	mutex.RUnlock()

	if sorted {
		sort.Slice(groupsCopy, func(i, j int) bool {
			if groupsCopy[i].CreateTime.Equal(groupsCopy[j].CreateTime) {
				return groupsCopy[i].GroupName < groupsCopy[j].GroupName
			}
			return groupsCopy[i].CreateTime.Before(groupsCopy[j].CreateTime)
		})
	}

	return groupsCopy
}
