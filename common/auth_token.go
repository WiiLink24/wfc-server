package common

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

func generateRandom(n int) []byte {
	key := make([]byte, n)

	read, err := rand.Read(key)
	if err != nil {
		panic(err)
	}

	if read != n {
		panic("short rand.Read()")
	}

	return key
}

var (
	// "WLNASKEY"
	authTokenMagic = [8]byte{0x57, 0x4C, 0x4E, 0x41, 0x53, 0x4B, 0x45, 0x59}

	loginTicketKey   = generateRandom(16)
	loginTicketIV    = generateRandom(16)
	loginTicketMagic = generateRandom(4)
	loginTicketBlock = func() cipher.Block {
		b, err := aes.NewCipher(loginTicketKey)
		ShouldNotError(err)
		return b
	}()
)

var (
	ErrTokenMagic   = errors.New("invalid auth token or login ticket magic")
	ErrTokenExpired = errors.New("auth token or login ticket expired")
	ErrTokenLength  = errors.New("invalid auth token or login ticket length")
)

type NASAuthToken struct {
	UserID            uint64
	ConsoleFriendCode uint64
	Region            byte
	Lang              byte
	UnitCode          byte
	GameCode          [4]byte
	GsbrCode          [16]byte
	Challenge         [8]byte
	InGameScreenName  [64]byte
	Magic             [8]byte
}

const nasAuthTokenSize = 119

func (t NASAuthToken) Marshal() string {
	var out [nasAuthTokenSize]byte
	binary.LittleEndian.PutUint64(out[0:8], t.UserID)
	binary.LittleEndian.PutUint64(out[8:16], t.ConsoleFriendCode)
	out[16] = t.Region
	out[17] = t.Lang
	out[18] = t.UnitCode
	copy(out[19:23], t.GameCode[:])
	copy(out[23:39], t.GsbrCode[:])
	copy(out[39:47], t.Challenge[:])
	copy(out[47:111], t.InGameScreenName[:])
	copy(out[111:119], authTokenMagic[:])

	return "WLNAS" + Base64DwcEncoding.EncodeToString(out[:])
}

func (t *NASAuthToken) Unmarshal(data string) error {
	if !strings.HasPrefix(data, "WLNAS") {
		return ErrTokenLength
	}

	blob, err := Base64DwcEncoding.DecodeString(data[5:])
	if err != nil {
		return err
	}

	if len(blob) != nasAuthTokenSize {
		return ErrTokenLength
	}

	if !bytes.Equal(blob[111:119], authTokenMagic[:]) {
		return ErrTokenMagic
	}

	t.UserID = binary.LittleEndian.Uint64(blob[0:8])
	t.ConsoleFriendCode = binary.LittleEndian.Uint64(blob[8:16])
	t.Region = blob[16]
	t.Lang = blob[17]
	t.UnitCode = blob[18]
	copy(t.GameCode[:], blob[19:23])
	copy(t.GsbrCode[:], blob[23:39])
	copy(t.Challenge[:], blob[39:47])
	copy(t.InGameScreenName[:], blob[47:111])
	copy(t.Magic[:], blob[111:119])

	return nil
}

type GPCMLoginTicket struct {
	IssueTime uint64
	ProfileID uint32
	Magic     [4]byte
}

const gpcmLoginTicketSize = aes.BlockSize

func (t GPCMLoginTicket) Marshal() string {
	t.IssueTime = uint64(time.Now().UTC().Unix())

	var data [aes.BlockSize]byte
	binary.LittleEndian.PutUint64(data[0:8], t.IssueTime)
	binary.LittleEndian.PutUint32(data[8:12], t.ProfileID)
	copy(data[12:16], loginTicketMagic)

	for i := 0; i < aes.BlockSize; i++ {
		data[i] ^= loginTicketIV[i]
	}
	loginTicketBlock.Encrypt(data[:], data[:])

	var enc [24]byte
	base64.StdEncoding.Encode(enc[:], data[:])
	return string(enc[:])
}

func (t *GPCMLoginTicket) Unmarshal(ticket string) error {
	var blob [aes.BlockSize]byte
	if base64.StdEncoding.DecodedLen(len(ticket)) < aes.BlockSize || len(ticket) != base64.StdEncoding.EncodedLen(aes.BlockSize) {
		// Decode normally to preserve exact error semantics
		decoded, err := base64.StdEncoding.DecodeString(ticket)
		if err != nil {
			return err
		}
		if len(decoded) != gpcmLoginTicketSize {
			return ErrTokenLength
		}
		copy(blob[:], decoded)
	} else {
		n, err := base64.StdEncoding.Decode(blob[:], []byte(ticket))
		if err != nil {
			return err
		}
		if n != gpcmLoginTicketSize {
			return ErrTokenLength
		}
	}

	loginTicketBlock.Decrypt(blob[:], blob[:])
	for i := 0; i < aes.BlockSize; i++ {
		blob[i] ^= loginTicketIV[i]
	}

	t.IssueTime = binary.LittleEndian.Uint64(blob[0:8])
	t.ProfileID = binary.LittleEndian.Uint32(blob[8:12])
	copy(t.Magic[:], blob[12:16])

	if !bytes.Equal(t.Magic[:], loginTicketMagic) {
		return ErrTokenMagic
	}

	currentTime := time.Now().UTC()
	issueTime := time.Unix(int64(t.IssueTime), 0)
	if issueTime.Before(currentTime.Add(-48*time.Hour)) || issueTime.After(currentTime) {
		return ErrTokenExpired
	}

	return nil
}
