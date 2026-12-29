package common

import (
	"bytes"
	"testing"
)

func refFunc7e(encxkey []byte, d byte) byte {
	a := encxkey[256]
	b := encxkey[257]
	c := encxkey[a]
	encxkey[256] = (a + 1) & 0xff
	encxkey[257] = (b + c) & 0xff

	a = encxkey[260]
	b = encxkey[257]
	b = encxkey[b]
	c = encxkey[a]
	encxkey[a] = b

	a = encxkey[259]
	b = encxkey[257]
	a = encxkey[a]
	encxkey[b] = a

	a = encxkey[256]
	b = encxkey[259]
	a = encxkey[a]
	encxkey[b] = a

	a = encxkey[256]
	encxkey[a] = c

	b = encxkey[258]
	a = encxkey[c]
	c = encxkey[259]
	b = (a + b) & 0xff
	encxkey[258] = b

	a = b
	c = encxkey[c]
	b = encxkey[257]
	b = encxkey[b]
	a = encxkey[a]
	c = (b + c) & 0xff
	b = encxkey[260]
	b = encxkey[b]
	c = (b + c) & 0xff
	b = encxkey[c]
	c = encxkey[256]
	c = encxkey[c]
	a = (a + c) & 0xff
	c = encxkey[b]
	b = encxkey[a]
	c ^= b ^ d
	encxkey[260] = c
	encxkey[259] = d

	return c
}

func TestFunc6eEquivalence(t *testing.T) {
	var k1 [261]byte
	for i := range k1 {
		k1[i] = byte((i*37 + 13) & 0xff)
	}
	k2 := k1

	d1 := make([]byte, 512)
	for i := range d1 {
		d1[i] = byte(i*19 + 5)
	}
	d2 := append([]byte(nil), d1...)

	func6e(&k1, d1)
	for i := range d2 {
		d2[i] = refFunc7e(k2[:], d2[i])
	}

	if !bytes.Equal(d1, d2) || k1 != k2 {
		t.Fatalf("func6e mismatch:\nd1[:16]=%x\nd2[:16]=%x", d1[:16], d2[:16])
	}
}

func refMiiCRC(data RawMii) uint16 {
	crc := uint16(0)
	for _, val := range data.Data {
		for j := 0; j < 8; j++ {
			if crc&0x8000 != 0 {
				crc <<= 1
				crc ^= 0x1021
			} else {
				crc <<= 1
			}
			if val&0x80 != 0 {
				crc ^= 0x1
			}
			val <<= 1
		}
	}
	return crc
}

func TestMiiCRCEquivalence(t *testing.T) {
	var mii RawMii
	for i := range mii.Data {
		mii.Data[i] = byte(i*7 + 3)
	}
	got := mii.CalculateMiiCRC()
	want := refMiiCRC(mii)
	if got != want {
		t.Fatalf("CalculateMiiCRC() = 0x%04x, want 0x%04x", got, want)
	}
}

func TestHelpersEquivalence(t *testing.T) {
	ip, port := IPFormatToInt("192.168.123.45:27900")
	if uint32(ip) != 0xc0a87b2d || port != 27900 {
		t.Fatalf("IPFormatToInt got (%x, %d)", uint32(ip), port)
	}
	ip2, port2 := IPFormatToInt("10.0.0.1")
	if uint32(ip2) != 0x0a000001 || port2 != 0 {
		t.Fatalf("IPFormatToInt no port got (%x, %d)", uint32(ip2), port2)
	}
	if b := IPFormatBytes("192.168.1.2:80"); !bytes.Equal(b, []byte{192, 168, 1, 2}) {
		t.Fatalf("IPFormatBytes got %v", b)
	}
	if got := Base32Encode(8467681766588); got != "7me4ijr5s" {
		t.Fatalf("Base32Encode(8467681766588) = %s, want 7me4ijr5s", got)
	}
	if got := GetRawFriendCodeString(123456789012, false); got != "1234-5678-9012" {
		t.Fatalf("GetRawFriendCodeString(false) = %s", got)
	}
	if got := GetRawFriendCodeString(123456789012, true); got != "2109-8765-4321" {
		t.Fatalf("GetRawFriendCodeString(true) = %s", got)
	}
	tk := GPCMLoginTicket{ProfileID: 99999}
	s := tk.Marshal()
	var out GPCMLoginTicket
	if err := out.Unmarshal(s); err != nil {
		t.Fatalf("GPCMLoginTicket.Unmarshal failed: %v", err)
	}
	if out.ProfileID != 99999 {
		t.Fatalf("GPCMLoginTicket ProfileID = %d, want 99999", out.ProfileID)
	}
}
