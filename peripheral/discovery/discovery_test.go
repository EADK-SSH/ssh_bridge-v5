package discovery

import (
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"
)

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	_ = c.Close()
	return port
}

func waitStatus(t *testing.T, s *Server, cond func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := s.Status()
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("status condition not met: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEnvPortOverride(t *testing.T) {
	cases := []struct {
		val  string
		want int
	}{
		{"", 0}, {"abc", 0}, {"0", 0}, {"-1", 0}, {"65536", 0}, {" 39071 ", 39071}, {"38472", 38472},
	}
	for _, c := range cases {
		t.Setenv("EADK_TEST_DISC_PORT", c.val)
		if got := envPortOverride("EADK_TEST_DISC_PORT"); got != c.want {
			t.Fatalf("envPortOverride(%q)=%d want %d", c.val, got, c.want)
		}
	}
}

func TestApplyInvalidPortRecordsError(t *testing.T) {
	s := New()
	s.Apply(true, 0, func(string) map[string]any { return map[string]any{"ok": true} })
	st := s.Status()
	if st["running"] != false || st["listen_count"] != 0 || st["error"] != "invalid discovery port" {
		t.Fatalf("invalid port status=%+v", st)
	}
	s.Close()
}

func TestApplyAndUDPProtocols(t *testing.T) {
	portEADK, portSSHBM := freeUDPPort(t), freeUDPPort(t)
	t.Setenv("EADK_DISCOVERY_PORT", strconv.Itoa(portEADK))
	t.Setenv("EADK_DISCOVERY_SSHBM_PORT", strconv.Itoa(portSSHBM))
	s := New()
	defer s.Close()
	s.Apply(true, 18071, func(proto string) map[string]any {
		if proto == ProtoEADK || proto == ProtoSSHBM {
			return map[string]any{"alias": "unit-test", "port": 18071}
		}
		return nil
	})
	st := waitStatus(t, s, func(m map[string]any) bool { return m["listen_count"] == 2 && m["error"] == "" })
	if st["running"] != true || st["port"] != portEADK || st["sshbm_port"] != portSSHBM {
		t.Fatalf("status=%+v", st)
	}
	for _, c := range []struct {
		port  int
		proto string
	}{{portEADK, ProtoEADK}, {portSSHBM, ProtoSSHBM}} {
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: c.port})
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write([]byte(c.proto)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 2048)
		n, err := conn.Read(buf)
		_ = conn.Close()
		if err != nil {
			t.Fatalf("read %s: %v", c.proto, err)
		}
		var got map[string]any
		if err := json.Unmarshal(buf[:n], &got); err != nil {
			t.Fatalf("decode %s: %v (%q)", c.proto, err, buf[:n])
		}
		if got["proto"] != c.proto || got["alias"] != "unit-test" {
			t.Fatalf("response %s=%+v", c.proto, got)
		}
	}
	s.Close()
	if st := s.Status(); st["running"] != false || st["listen_count"] != 0 || st["enable"] != false {
		t.Fatalf("after close status=%+v", st)
	}
}

func TestListenConflictReportsError(t *testing.T) {
	occupied, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	busyPort := occupied.LocalAddr().(*net.UDPAddr).Port
	freePort := freeUDPPort(t)
	t.Setenv("EADK_DISCOVERY_PORT", strconv.Itoa(busyPort))
	t.Setenv("EADK_DISCOVERY_SSHBM_PORT", strconv.Itoa(freePort))
	s := New()
	defer s.Close()
	s.Apply(true, 18071, func(string) map[string]any { return map[string]any{"ok": true} })
	st := waitStatus(t, s, func(m map[string]any) bool { return m["listen_count"] == 1 })
	if st["error"] == nil || st["error"] == "" {
		t.Fatalf("expected listen conflict error, status=%+v", st)
	}
}
