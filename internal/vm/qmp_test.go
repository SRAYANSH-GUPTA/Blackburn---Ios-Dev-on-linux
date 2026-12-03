package vm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQMPUnixProtocolMethodsAndEvents(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "qmp.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	commands := make(chan string, 8)
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		if _, err = fmt.Fprintln(conn, `{"QMP":{"version":{},"capabilities":[]}}`); err != nil {
			serverErr <- err
			return
		}
		for {
			line, e := reader.ReadBytes('\n')
			if e != nil {
				serverErr <- e
				return
			}
			var req struct {
				Execute string         `json:"execute"`
				ID      uint64         `json:"id"`
				Args    map[string]any `json:"arguments"`
			}
			if e = json.Unmarshal(line, &req); e != nil {
				serverErr <- e
				return
			}
			commands <- req.Execute
			if req.Execute == "query-status" {
				_, _ = fmt.Fprintln(conn, `{"event":"RESUME"}`)
				_, _ = fmt.Fprintf(conn, `{"return":{"status":"running","running":true},"id":%d}`+"\n", req.ID)
			} else {
				_, _ = fmt.Fprintf(conn, `{"return":{},"id":%d}`+"\n", req.ID)
			}
		}
	}()
	q, err := Connect(context.Background(), socket)
	if err != nil {
		t.Fatal(err)
	}
	status, err := q.QueryStatus()
	if err != nil || status["status"] != "running" || status["running"] != true {
		t.Fatalf("status=%v err=%v", status, err)
	}
	if err = q.Screendump(filepath.Join(t.TempDir(), "screen.ppm")); err != nil {
		t.Fatal(err)
	}
	if err = q.SystemPowerdown(); err != nil {
		t.Fatal(err)
	}
	if err = q.SendKey([]string{"ctrl", "alt", "f2"}, 50); err != nil {
		t.Fatal(err)
	}
	if err = q.SendKey(nil, 0); err == nil {
		t.Fatal("empty key list accepted")
	}
	if err = q.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err == nil {
		t.Fatalf("server shutdown: %v", err)
	}
	close(commands)
	var got []string
	for command := range commands {
		got = append(got, command)
	}
	want := []string{"qmp_capabilities", "query-status", "screendump", "system_powerdown", "send-key"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("QMP commands=%v want %v", got, want)
	}
}

func TestQMPRejectsMissingGreeting(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "bad-qmp.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_, _ = fmt.Fprintln(conn, `{"other":{}}`)
			_ = conn.Close()
		}
	}()
	if _, err = Connect(context.Background(), socket); err == nil {
		t.Fatal("non-QMP greeting accepted")
	}
}

func TestQMPCommandContextTimesOutOnSilentPeer(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "silent-qmp.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = fmt.Fprintln(conn, `{"QMP":{}}`)
		reader := bufio.NewReader(conn)
		_, _ = reader.ReadBytes('\n') // qmp_capabilities
		_, _ = fmt.Fprintln(conn, `{"return":{},"id":1}`)
		<-done // ignore query-status so client deadline triggers
	}()
	q, err := Connect(context.Background(), socket)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err = q.QueryStatusContext(ctx); err == nil {
		t.Fatal("expected QMP deadline error on silent peer")
	}
}
