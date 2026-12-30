package service

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// The file contains individual failed frames, not a continuous TCP capture.
// Feed each frame in fragments, followed by a complete known-good frame.
func TestFieldCRCReplay(t *testing.T) {
	path := os.Getenv("LESHAN_REPLAY_LOG")
	if path == "" {
		t.Skip("set LESHAN_REPLAY_LOG to a local server log")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	parser := NewFrameParser()
	valid := BuildPacket(&Packet{ParamType: PTNeedleCount, ParamNo: PNNeedleCount, Data: []byte{0, 0, 0, 42}})
	count := 0
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 65536), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, "[TCP] Invalid packet from") || !strings.Contains(line, "crc mismatch") {
			continue
		}
		_, raw, found := strings.Cut(line, " raw=")
		if !found {
			t.Fatal("missing frame bytes")
		}
		frame, err := hex.DecodeString(strings.Join(strings.Fields(raw), ""))
		if err != nil || len(frame) < HeaderSize+CRC16Size {
			t.Fatalf("invalid log sample %d: %v", count, err)
		}
		if len(parser.Push(frame[:10])) != 0 {
			t.Fatal("fragment dispatched")
		}
		packets := parser.Push(append(frame[10:], valid...))
		if len(packets) != 2 || !strings.Contains(packets[0].ParseError, "crc mismatch") || packets[1].ParseError != "" || !bytes.Equal(packets[1].Raw, valid) || parser.PendingLen() != 0 {
			t.Fatalf("unexpected replay result at sample %d", count+1)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no CRC samples found")
	}
	t.Logf("captured CRC frames rejected=%d, subsequent complete frames parsed=%d", count, count)
}
