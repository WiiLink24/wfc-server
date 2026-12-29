package main

import (
	"net"
	"net/rpc"
	"testing"
	"wwfc/common"
)

type benchRPC struct{}

func (b *benchRPC) Echo(args RPCPacket, _ *struct{}) error {
	return nil
}

func BenchmarkNetRPCPacket(b *testing.B) {
	srv := rpc.NewServer()
	if err := srv.RegisterName("RPCPacket", &benchRPC{}); err != nil {
		b.Fatal(err)
	}
	c1, c2 := net.Pipe()
	go srv.ServeConn(c2)
	client := rpc.NewClient(c1)
	defer func() {
		_ = client.Close()
		_ = c2.Close()
	}()

	pkt := RPCPacket{
		Server:  "gpcm",
		Index:   42,
		Address: "127.0.0.1:12345",
		Data:    []byte(`\ka\\final\`),
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := client.Call("RPCPacket.Echo", pkt, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBinaryIPCPacket(b *testing.B) {
	c1, c2 := net.Pipe()
	s1 := common.NewIPCStream(c1)
	s2 := common.NewIPCStream(c2)
	defer func() {
		_ = s1.Close()
		_ = s2.Close()
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := s2.ReadFrame(); err != nil {
				return
			}
		}
	}()

	data := []byte(`\ka\\final\`)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := s1.WritePacket(common.ServerIDGPCM, 42, "127.0.0.1:12345", data); err != nil {
			b.Fatal(err)
		}
	}
	_ = s1.Close()
	<-done
}
