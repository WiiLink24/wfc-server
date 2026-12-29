package qr2

import (
	"encoding/gob"
	"os"
	"strconv"
	"wwfc/common"
)

type LoginInfo struct {
	ProfileID           uint32
	GameCode            string
	InGameName          string
	ConsoleFriendCode   uint64
	FriendKeyGame       string
	GPPublicIP          string
	NeedsExploit        bool
	DeviceAuthenticated bool
	Restricted          bool
	session             *Session
}

var logins = map[uint32]*LoginInfo{}

func Login(profileID uint32, gameCode string, inGameName string, consoleFriendCode uint64, fcGame string, publicIP string, needsExploit bool, deviceAuthenticated bool, restricted bool) {
	mutex.Lock()
	defer mutex.Unlock()

	logins[profileID] = &LoginInfo{
		ProfileID:           profileID,
		GameCode:            gameCode,
		InGameName:          inGameName,
		ConsoleFriendCode:   consoleFriendCode,
		FriendKeyGame:       fcGame,
		GPPublicIP:          publicIP,
		NeedsExploit:        needsExploit,
		DeviceAuthenticated: deviceAuthenticated,
		Restricted:          restricted,
		session:             nil,
	}
}

func SetDeviceAuthenticated(profileID uint32) {
	mutex.Lock()
	defer mutex.Unlock()

	if login, exists := logins[profileID]; exists {
		login.DeviceAuthenticated = true
		if login.session != nil {
			login.session.beginDataWrite()
			login.session.Data["+deviceauth"] = "1"
			login.session.commitDataWrite()
		}
	}
}

func Logout(profileID uint32) {
	mutex.Lock()
	defer mutex.Unlock()

	// Delete login's session
	if login, exists := logins[profileID]; exists {
		if login.session != nil {
			removeSession(makeLookupAddr(login.session.Addr.String()))
		}
	}

	delete(logins, profileID)
}

func GetMyGroupInfo(profileId uint32) (groupName string, isPrivate bool, aid string) {
	mutex.RLock()
	defer mutex.RUnlock()

	login := logins[profileId]
	if login == nil || login.session == nil || login.session.groupPointer == nil {
		return "", false, ""
	}

	return login.session.GroupName, login.session.groupPointer.MatchType == "2" || login.session.groupPointer.MatchType == "3", login.session.Data["+aid"]
}

// Save logins to a file. Expects the mutex to be locked.
func saveLogins() error {
	file, err := os.OpenFile("state/qr2_logins.gob", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer func() {
		common.ShouldNotError(file.Close())
	}()

	encoder := gob.NewEncoder(file)
	return encoder.Encode(logins)
}

// Load logins from a file. Expects the mutex to be locked, and the sessions to already be loaded.
func loadLogins() error {
	file, err := os.Open("state/qr2_logins.gob")
	if err != nil {
		return err
	}
	defer func() {
		common.ShouldNotError(file.Close())
	}()

	decoder := gob.NewDecoder(file)
	err = decoder.Decode(&logins)
	if err != nil {
		return err
	}

	for _, session := range sessions {
		dwcPid := session.Data["dwc_pid"]
		if dwcPid == "" {
			continue
		}

		profileID, err := strconv.ParseUint(dwcPid, 10, 32)
		if err != nil {
			continue
		}

		if login, exists := logins[uint32(profileID)]; exists {
			login.session = session
			session.login = login
		}
	}

	return nil
}
