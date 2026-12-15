package hostrelay

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPortsFromEnv(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://host.docker.internal:11434/v1")
	t.Setenv("EMBEDDING_BASE_URL", "http://HOST.docker.internal:11434/v1") // same port once
	t.Setenv("RERANK_URL", "http://host.docker.internal:8000")
	if got, want := PortsFromEnv(), []string{"11434", "8000"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ports %v, want %v", got, want)
	}

	t.Setenv("OPENAI_BASE_URL", "https://api.openai.com/v1")
	t.Setenv("EMBEDDING_BASE_URL", "")
	t.Setenv("RERANK_URL", "")
	if got := PortsFromEnv(); len(got) != 0 {
		t.Errorf("ports %v, want none for a remote API", got)
	}
}

// echoServer answers each line with "echo: <line>".
func echoServer(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				c.Write([]byte("echo: " + line))
			}()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln
}

func freeAddr(t *testing.T, host string) string {
	t.Helper()
	ln, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func ask(addr string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("hi\n"))
	return bufio.NewReader(c).ReadString('\n')
}

func startRelay(t *testing.T, r Relay) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.Run(ctx, 20*time.Millisecond)
}

// eventually retries f for up to two seconds.
func eventually(f func() bool) bool {
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if f() {
			return true
		}
	}
	return false
}

// 127.0.0.2 stands in for the bridge address: on Linux all of 127/8 is
// loopback.

func TestRelayForwards(t *testing.T) {
	target := echoServer(t, "127.0.0.1:0").Addr().String()
	listen := freeAddr(t, "127.0.0.2")
	startRelay(t, Relay{Listen: listen, Target: target})

	var got string
	if !eventually(func() bool { got, _ = ask(listen); return got != "" }) {
		t.Fatal("relay never answered")
	}
	if got != "echo: hi\n" {
		t.Fatalf("got %q", got)
	}
}

func TestRelayWaitsForTarget(t *testing.T) {
	target := freeAddr(t, "127.0.0.1")
	listen := freeAddr(t, "127.0.0.2")
	startRelay(t, Relay{Listen: listen, Target: target})

	time.Sleep(100 * time.Millisecond)
	if _, err := net.DialTimeout("tcp", listen, 200*time.Millisecond); err == nil {
		t.Fatal("relay listened with nothing to relay to")
	}
	// The server comes up later: the relay follows.
	echoServer(t, target)
	if !eventually(func() bool { got, _ := ask(listen); return got == "echo: hi\n" }) {
		t.Fatal("relay did not start once the target answered")
	}
}

func TestRelayStandsAsideWhenAddressTaken(t *testing.T) {
	target := echoServer(t, "127.0.0.1:0").Addr().String()
	// Something else (a server already listening on the bridge) holds it.
	occupant, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("cannot listen on 127.0.0.2: %v", err)
	}
	defer occupant.Close()
	go func() {
		for {
			c, err := occupant.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("occupant\n"))
			c.Close()
		}
	}()
	startRelay(t, Relay{Listen: occupant.Addr().String(), Target: target})

	time.Sleep(100 * time.Millisecond)
	got, err := ask(occupant.Addr().String())
	if err != nil || !strings.HasPrefix(got, "occupant") {
		t.Fatalf("got %q, %v: the relay should have stood aside", got, err)
	}
}

func TestListenFailureNamesRootlessDocker(t *testing.T) {
	// 192.0.2.1 (TEST-NET-1) is no interface's address, as the Docker bridge
	// address is not the host's under rootless Docker.
	_, err := net.Listen("tcp", "192.0.2.1:0")
	if err == nil {
		t.Skip("this machine has 192.0.2.1")
	}
	level, reason := listenFailure(err)
	if level != slog.LevelWarn || !strings.Contains(reason, "rootless") {
		t.Errorf("got %v %q, want a warning naming rootless Docker", level, reason)
	}

	occupant, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupant.Close()
	_, err = net.Listen("tcp", occupant.Addr().String())
	if err == nil {
		t.Fatal("listened twice on one address")
	}
	if level, reason := listenFailure(err); level != slog.LevelInfo || strings.Contains(reason, "rootless") {
		t.Errorf("got %v %q for a taken address, want plain info", level, reason)
	}
}
