package common

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"unicode/utf16"
)

var (
	Base64DwcEncoding                = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789.-").WithPadding('*')
	Base64GamespyAlternativeEncoding = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789[]").WithPadding('_')
)

const base32Alpha = "0123456789abcdefghijklmnopqrstuv"

func Base32Encode(value uint64) string {
	var buf [13]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = base32Alpha[value&0x1f]
		value >>= 5
	}

	return string(buf[i:])
}

func Base64Convert(input string, fromEncoding, toEncoding *base64.Encoding) (string, error) {
	decoded, err := fromEncoding.DecodeString(input)
	if err != nil {
		return "", err
	}

	return toEncoding.EncodeToString(decoded), nil
}

func UTF16Encode(s string, order binary.ByteOrder) []byte {
	encoded := utf16.Encode([]rune(s))
	buf := make([]byte, len(encoded)*2)
	for i, v := range encoded {
		order.PutUint16(buf[i*2:], v)
	}
	return buf
}

func UTF16Decode(u []byte, order binary.ByteOrder) string {
	decoded := make([]uint16, len(u)/2)
	for i := range decoded {
		v := order.Uint16(u[i*2:])
		if v == 0 {
			decoded = decoded[:i]
			break
		}
		decoded[i] = v
	}
	return string(utf16.Decode(decoded))
}

func NullTerminatedString(u []byte) string {
	if i := bytes.IndexByte(u, 0); i >= 0 {
		return string(u[:i])
	}
	return string(u)
}
