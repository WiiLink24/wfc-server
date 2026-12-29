package gpcm

import (
	"os"
	"sync"
	"time"
)

var (
	motdFilepath   = "./motd.txt"
	motdMu         sync.RWMutex
	motdCached     string
	motdModTime    time.Time
	motdLastCheck  time.Time
	motdInitialized bool
)

func GetMessageOfTheDay() (string, error) {
	now := time.Now()
	motdMu.RLock()
	if motdInitialized && now.Sub(motdLastCheck) < 5*time.Second {
		val := motdCached
		motdMu.RUnlock()
		return val, nil
	}
	lastMod := motdModTime
	initialized := motdInitialized
	cached := motdCached
	motdMu.RUnlock()

	info, err := os.Stat(motdFilepath)
	if err != nil {
		return "", err
	}
	if initialized && !info.ModTime().After(lastMod) {
		motdMu.Lock()
		motdLastCheck = now
		motdMu.Unlock()
		return cached, nil
	}

	contents, err := os.ReadFile(motdFilepath)
	if err != nil {
		return "", err
	}
	val := string(contents)

	motdMu.Lock()
	motdCached = val
	motdModTime = info.ModTime()
	motdLastCheck = now
	motdInitialized = true
	motdMu.Unlock()

	return val, nil
}

