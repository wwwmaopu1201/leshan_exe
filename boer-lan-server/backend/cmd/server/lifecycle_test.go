package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStandaloneIgnoresClosedInput(t *testing.T) {
	t.Setenv("BOERLAN_PARENT_PIPE", "")
	if desktopLifetime(strings.NewReader("")).Done() != nil {
		t.Fatal("standalone backend depends on stdin")
	}
}

// Uses the real production listeners. Explicitly opt in on an idle test host.
func TestDesktopLifetime(t *testing.T) {
	if os.Getenv("BOERLAN_LIFETIME_CHILD") == "1" {
		main()
		return
	}
	if os.Getenv("BOERLAN_LIFETIME_TEST") != "1" {
		t.Skip("requires unused ports 8088 and 38400")
	}
	dir := t.TempDir()
	checkPorts := func() {
		for _, port := range []string{":8088", ":38400"} {
			ln, err := net.Listen("tcp", port)
			if err != nil {
				t.Fatal(err)
			}
			ln.Close()
		}
	}
	checkPorts()
	for run := 1; run <= 3; run++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDesktopLifetime$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "BOERLAN_LIFETIME_CHILD=1", "BOERLAN_PARENT_PIPE=1", "DATA_DIR="+dir, "DB_PATH="+filepath.Join(dir, "test.db"), "LOG_DIR="+dir, "PORT_FILE="+filepath.Join(dir, "port.txt"), "CONFIG_PATH="+filepath.Join(dir, "empty.yaml"))
		pipe, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Timeout: time.Second}
		deadline := time.Now().Add(12 * time.Second)
		for {
			resp, err := client.Get("http://127.0.0.1:8088/api/healthz")
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == 200 {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("server startup failed")
			}
			time.Sleep(50 * time.Millisecond)
		}
		var devices []net.Conn
		for i := 0; i < 44; i++ {
			conn, err := net.DialTimeout("tcp", "127.0.0.1:38400", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			devices = append(devices, conn)
		}
		time.Sleep(150 * time.Millisecond)
		start := time.Now()
		if err := pipe.Close(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		if elapsed > 5*time.Second {
			t.Fatalf("exit took %s", elapsed)
		}
		for _, c := range devices {
			c.SetReadDeadline(time.Now().Add(time.Second))
			_, err := io.Copy(io.Discard, c)
			c.Close()
			if e, ok := err.(net.Error); ok && e.Timeout() {
				t.Fatal("device socket still open")
			}
		}
		checkPorts()
		paths, _ := filepath.Glob(filepath.Join(dir, "server_*.log"))
		if len(paths) != 1 {
			t.Fatalf("logs %v", paths)
		}
		content, err := os.ReadFile(paths[0])
		if err != nil || strings.Count(string(content), "[lifecycle] stopped pid=") != run {
			t.Fatalf("missing shutdown log: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
		info, err := os.Stat(paths[0])
		if err != nil || info.Size() != int64(len(content)) {
			t.Fatal("log changed after exit")
		}
		t.Logf("cycle %d pid=%d shutdown=%s ports released, 44 sockets closed, log stable", run, cmd.Process.Pid, elapsed)
	}
}
