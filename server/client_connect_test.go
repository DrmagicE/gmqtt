package server_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/DrmagicE/gmqtt/config"
	_ "github.com/DrmagicE/gmqtt/persistence"
	"github.com/DrmagicE/gmqtt/server"
	_ "github.com/DrmagicE/gmqtt/topicalias/fifo"
)

func TestSecondConnectClosesConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(server.WithConfig(config.DefaultConfig()), server.WithTCPListener(ln))
	runErr := make(chan error, 1)
	go func() {
		runErr <- srv.Run()
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Stop(ctx); err != nil {
			t.Errorf("stop server: %v", err)
		}
		select {
		case err := <-runErr:
			if err != nil {
				t.Errorf("run server: %v", err)
			}
		case <-ctx.Done():
			t.Errorf("server did not stop: %v", ctx.Err())
		}
	})

	tests := []struct {
		name           string
		connect        []byte
		wantDisconnect bool
	}{
		{
			name:           "v3.1.1",
			connect:        []byte{0x10, 0x10, 0x00, 0x04, 'M', 'Q', 'T', 'T', 0x04, 0x02, 0x00, 0x3c, 0x00, 0x04, 'd', 'e', 'm', 'o'},
			wantDisconnect: false,
		},
		{
			name:           "v5.0",
			connect:        []byte{0x10, 0x11, 0x00, 0x04, 'M', 'Q', 'T', 'T', 0x05, 0x02, 0x00, 0x3c, 0x00, 0x00, 0x04, 'd', 'e', 'm', 'o'},
			wantDisconnect: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(conn)
			if _, err := conn.Write(tt.connect); err != nil {
				t.Fatal(err)
			}
			connack, err := readTestPacket(reader)
			if err != nil {
				t.Fatalf("read first CONNACK: %v", err)
			}
			if connack[0]>>4 != 2 {
				t.Fatalf("expected CONNACK, got packet type 0x%x", connack[0]>>4)
			}

			if _, err := conn.Write(tt.connect); err != nil {
				t.Fatal(err)
			}
			if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			response, err := readTestPacket(reader)
			if err == nil {
				if !tt.wantDisconnect {
					t.Fatalf("expected connection close after second CONNECT, got packet type 0x%x", response[0]>>4)
				}
				if len(response) < 3 || response[0]>>4 != 14 || response[2] != 0x82 {
					t.Fatalf("expected MQTT 5 DISCONNECT with reason 0x82, got % x", response)
				}
				_, err = readTestPacket(reader)
			}
			if !errors.Is(err, io.EOF) {
				t.Fatalf("expected connection close after second CONNECT, got %v", err)
			}
		})
	}
}

func readTestPacket(r *bufio.Reader) ([]byte, error) {
	firstByte, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	packet := []byte{firstByte}
	remainingLength := 0
	multiplier := 1
	for i := 0; i < 4; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		packet = append(packet, b)
		remainingLength += int(b&0x7f) * multiplier
		if b&0x80 == 0 {
			break
		}
		if i == 3 {
			return nil, errors.New("invalid MQTT remaining length")
		}
		multiplier *= 128
	}
	body := make([]byte, remainingLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append(packet, body...), nil
}
