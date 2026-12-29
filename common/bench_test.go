package common

import (
	"testing"
)

func BenchmarkParseGameSpyMessage(b *testing.B) {
	msg := `\login\\challenge\rc5lU5V5skphHnc1eSuXh8j2EzyI2TZP\authtoken\NDSLplmebUYep9V3q2CuPf5HRWoz0K3wJNzO1XqJog0QKHTIJczIu89ecAfhwKDlngIEztYsOJoH8c4zPrp\partnerid\11\response\394beecb14fa59feb8d4c3690975e24c\firewall\1\port\0\productid\11059\gamename\mariokartwii\namespaceid\16\sdkrevision\3\quiet\0\id\1\final\`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ParseGameSpyMessage(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCreateGameSpyMessage(b *testing.B) {
	cmd := GameSpyCommand{
		Command:      "lc",
		CommandValue: "2",
		OtherValues: map[string]string{
			"sesskey":    "07187200",
			"proof":      "b0a0e576b28861f2512b943daf374158",
			"userid":     "8467681766588",
			"profileid":  "1",
			"uniquenick": "7me4ijr5sRMCJ3cf1asa@nds",
			"lt":         "MDEyMzQ1Njc4OTBBQkNERUY=",
			"id":         "1",
		},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = CreateGameSpyMessage(cmd)
	}
}

func BenchmarkEncryptTypeX(b *testing.B) {
	key := []byte("g3T9sP")
	challenge := []byte("12345678")
	data := make([]byte, 512)
	for i := range data {
		data[i] = byte(i)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = EncryptTypeX(key, challenge, data)
	}
}

func BenchmarkEncryptTypeXToPooled(b *testing.B) {
	key := []byte("g3T9sP")
	challenge := []byte("12345678")
	data := make([]byte, 512)
	dst := make([]byte, 0, 540)
	for i := range data {
		data[i] = byte(i)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = EncryptTypeXTo(dst[:0], key, challenge, data)
	}
}

func BenchmarkIPFormatToInt(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = IPFormatToInt("192.168.123.45:27900")
	}
}

func BenchmarkIPFormatToString(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = IPFormatToString("192.168.123.45:27900")
	}
}

func BenchmarkBase32Encode(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Base32Encode(8467681766588)
	}
}

func BenchmarkRandomString(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = RandomString(16)
	}
}

func BenchmarkAuthTokenRoundTrip(b *testing.B) {
	t := GPCMLoginTicket{ProfileID: 123456}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s := t.Marshal()
		var out GPCMLoginTicket
		if err := out.Unmarshal(s); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCalcFriendCodeString(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = CalcFriendCodeString(1000004498, "RMCE")
	}
}

func BenchmarkCalculateMiiCRC(b *testing.B) {
	var mii RawMii
	for i := range mii.Data {
		mii.Data[i] = byte(i * 7)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = mii.CalculateMiiCRC()
	}
}
