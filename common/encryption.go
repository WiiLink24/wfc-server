package common

import (
	"time"
)

// EncryptTypeX encrypts data into a newly allocated buffer.
func EncryptTypeX(key []byte, challenge []byte, data []byte) []byte {
	return EncryptTypeXTo(make([]byte, 0, 20+len(data)), key, challenge, data)
}

// EncryptTypeXTo encrypts data into dst (reusing its backing array when large enough),
// enabling zero-allocation encryption with pooled buffers.
func EncryptTypeXTo(dst []byte, key []byte, challenge []byte, data []byte) []byte {
	need := 20 + len(data)
	var returnData []byte
	if cap(dst) >= need {
		returnData = dst[:need]
	} else {
		returnData = make([]byte, need)
	}
	copy(returnData[20:], data)

	rnd := time.Now().Unix()
	keyLen := len(key)
	chalLen := len(challenge)

	for i := 0; i < 20; i++ {
		rnd = (rnd * 0x343FD) + 0x269EC3
		returnData[i] = byte(rnd ^ int64(key[i%keyLen]) ^ int64(challenge[i%chalLen]))
	}

	headerLen := 7
	returnData[0] = byte((headerLen - 2) ^ 0xec)
	returnData[1] = 0x00
	returnData[2] = 0x00
	returnData[headerLen-1] = byte((20 - headerLen) ^ 0xea)

	var encxkey [261]byte
	payload := initEncrypt(&encxkey, key, challenge, returnData)
	func6e(&encxkey, payload)

	return returnData
}

func initEncrypt(encxkey *[261]byte, key, validate, data []byte) []byte {
	// TODO: Bounds
	headerLen := (data[0] ^ 0xec) + 2
	dataStart := data[headerLen-1] ^ 0xea

	enctypexFuncX(encxkey, key, validate, data[headerLen:headerLen+dataStart])
	return data[headerLen+dataStart:]
}

func enctypexFuncX(encxkey *[261]byte, key, challenge, data []byte) {
	keyLen := len(key)
	for i := 0; i < len(data); i++ {
		challenge[(int(key[i%keyLen])*i)&7] ^= challenge[i&7] ^ data[i]
	}

	func4(encxkey, challenge, 8)
}

func func4(encxkey *[261]byte, challenge []byte, challengeLen int) {
	for i := 0; i < 256; i++ {
		encxkey[i] = byte(i)
	}

	n1 := 0
	n2 := 0
	t1 := 0
	for i := 255; i != -1; i-- {
		t1, n1, n2 = func5(encxkey, i, challenge, challengeLen, n1, n2)
		encxkey[i], encxkey[t1] = encxkey[t1], encxkey[i]
	}

	encxkey[256] = encxkey[1]
	encxkey[257] = encxkey[3]
	encxkey[258] = encxkey[5]
	encxkey[259] = encxkey[7]
	encxkey[260] = encxkey[n1&0xff]
}

func func5(encxkey *[261]byte, cnt int, id []byte, idLen, n1, n2 int) (int, int, int) {
	if cnt == 0 {
		return 0, n1, n2
	}

	mask := 1
	for cnt > 1 && mask < cnt {
		mask = (mask << 1) + 1
	}

	i := 0
	var tmp int
	for {
		n1 = int(encxkey[byte(n1)] + id[n2])
		n2++

		if n2 >= idLen {
			n2 = 0
			n1 += idLen
		}

		tmp = n1 & mask

		i++
		if i > 11 {
			tmp %= cnt
		}

		if tmp <= cnt {
			return tmp, n1, n2
		}
	}
}

func func6e(encxkey *[261]byte, data []byte) {
	k256 := encxkey[256]
	k257 := encxkey[257]
	k258 := encxkey[258]
	k259 := encxkey[259]
	k260 := encxkey[260]

	for i, d := range data {
		c := encxkey[k256]
		k256++
		k257 += c

		a := k260
		b := encxkey[k257]
		c = encxkey[a]
		encxkey[a] = b

		a = encxkey[k259]
		b = k257
		encxkey[b] = a

		a = encxkey[k256]
		b = k259
		encxkey[b] = a

		encxkey[k256] = c

		k258 += encxkey[c]
		a = encxkey[k258]
		c = encxkey[k259]
		b = encxkey[k257]
		c += b
		b = encxkey[k260]
		c += b
		b = encxkey[c]
		c = encxkey[k256]
		a += c
		c = encxkey[b] ^ encxkey[a] ^ d
		k260 = c
		k259 = d
		data[i] = c
	}

	encxkey[256] = k256
	encxkey[257] = k257
	encxkey[258] = k258
	encxkey[259] = k259
	encxkey[260] = k260
}
