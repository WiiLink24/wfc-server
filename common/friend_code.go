package common

import (
	"crypto/md5"
	"encoding/binary"
	"strings"
)

const (
	fcCRC8 = iota
	fcMD5  = iota
)

var crc8Table = func() [256]byte {
	var table [256]byte
	poly := byte(0x07)

	for i := 0; i < 256; i++ {
		crc := byte(i)

		for j := 0; j < 8; j++ {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ poly
			} else {
				crc <<= 1
			}
		}

		table[i] = crc
	}

	return table
}()

func crc8(data []byte) byte {
	crc := byte(0)

	for _, b := range data {
		crc = crc8Table[crc^b]
	}

	return crc
}

func getCRCType(gameId string) (crcType byte, reverse bool) {
	reverse = false

	if strings.HasPrefix(gameId, "RSB") || strings.HasPrefix(gameId, "RPB") {
		crcType = fcCRC8
		return
	}

	if strings.HasPrefix(gameId, "HDM") || strings.HasPrefix(gameId, "WDM") {
		crcType = fcCRC8
		reverse = true
		return
	}

	switch gameId[0] {
	case 'R', 'S', 'H', 'W', 'X', 'Y':
		crcType = fcMD5

	default:
		crcType = fcCRC8
	}

	return
}

func CalcFriendCode(pid uint32, gameId string) uint64 {
	if pid == 0 {
		return 0
	}

	var buffer [8]byte
	binary.LittleEndian.PutUint32(buffer[:4], pid)
	buffer[4] = gameId[3]
	buffer[5] = gameId[2]
	buffer[6] = gameId[1]
	buffer[7] = gameId[0]

	crc, _ := getCRCType(gameId)

	if crc == fcCRC8 {
		return uint64(pid) | (uint64(crc8(buffer[:])&0x7f) << 32)
	}

	digest := md5.Sum(buffer[:])
	return uint64(pid) | (uint64(digest[0]&0xfe) << 31)
}

func CalcFriendCodeString(pid uint32, gameId string) string {
	_, reverse := getCRCType(gameId)

	return GetRawFriendCodeString(CalcFriendCode(pid, gameId), reverse)
}

func GetRawFriendCodeString(fc uint64, reverse bool) string {
	if fc > 999999999999 {
		fc = 999999999999
	}

	var digits [12]byte
	for i := 11; i >= 0; i-- {
		digits[i] = byte('0' + fc%10)
		fc /= 10
	}

	var out [14]byte
	if reverse {
		out[0], out[1], out[2], out[3] = digits[11], digits[10], digits[9], digits[8]
		out[4] = '-'
		out[5], out[6], out[7], out[8] = digits[7], digits[6], digits[5], digits[4]
		out[9] = '-'
		out[10], out[11], out[12], out[13] = digits[3], digits[2], digits[1], digits[0]
	} else {
		copy(out[0:4], digits[0:4])
		out[4] = '-'
		copy(out[5:9], digits[4:8])
		out[9] = '-'
		copy(out[10:14], digits[8:12])
	}

	return string(out[:])
}
