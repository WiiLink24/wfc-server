package common

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"strings"
	"unicode/utf16"
)

// BytesToLatin1String converts ASCII bytes directly to a string, preserving
// Latin-1 rune-to-UTF-8 expansion if any byte >= 0x80 is present.
func BytesToLatin1String(data []byte) string {
	for _, b := range data {
		if b >= 0x80 {
			var sb strings.Builder
			sb.Grow(len(data))
			for _, c := range data {
				sb.WriteRune(rune(c))
			}
			return sb.String()
		}
	}
	return string(data)
}

// NormalizeMKWRK strips regional suffixes (0-5) from Mario Kart Wii vs_/bt_ keys.
func NormalizeMKWRK(rk string) string {
	if len(rk) == 4 && (strings.HasPrefix(rk, "vs_") || strings.HasPrefix(rk, "bt_")) && rk[3] >= '0' && rk[3] < '6' {
		return rk[:2]
	}
	return rk
}

const letterChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func RandomString(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letterChars[rand.IntN(len(letterChars))]
	}
	return string(b)
}

const hexCharsLen = len("0123456789abcdefabcdef")

func RandomHexString(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letterChars[rand.IntN(hexCharsLen)]
	}
	return string(b)
}

func UTF16ToByteArray(wideString []uint16) []byte {
	byteArray := make([]byte, len(wideString)*2)
	for i, b := range wideString {
		byteArray[(i*2)+0] = byte(b >> 8)
		byteArray[(i*2)+1] = byte(b >> 0)
	}
	return byteArray
}

func GetString(buf []byte) (string, error) {
	nullTerminator := bytes.IndexByte(buf, 0)

	if nullTerminator == -1 {
		return "", errors.New("buf is not null-terminated")
	}

	return string(buf[:nullTerminator]), nil
}

func GetWideString(buf []byte, byteOrder binary.ByteOrder) (string, error) {
	maxLen := len(buf) / 2
	utf16String := make([]uint16, 0, maxLen)
	for i := 0; i < maxLen; i++ {
		v := byteOrder.Uint16(buf[i*2 : i*2+2])
		if v == 0 {
			break
		}

		utf16String = append(utf16String, v)
	}
	return string(utf16.Decode(utf16String)), nil
}

// IsUppercaseAlphanumeric checks if the given string is composed exclusively of uppercase alphanumeric characters.
func IsUppercaseAlphanumeric(str string) bool {
	strLength := len(str)

	if strLength == 0 {
		return false
	}

	for i := 0; i < strLength; i++ {
		c := str[i]

		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') {
			return false
		}
	}

	return true
}

func StringInSlice(str string, slice []string) bool {
	for _, s := range slice {
		if s == str {
			return true
		}
	}
	return false
}
