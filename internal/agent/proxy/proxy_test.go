package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestLANProxyHTTPAndWebSocket(t *testing.T) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	var gotHost, gotOrigin string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotOrigin = r.Header.Get("Origin")
		if r.URL.Path == "/ws" {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, append([]byte("echo:"), msg...))
			return
		}
		_, _ = io.WriteString(w, "ok-from-hub")
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, _ := net.SplitHostPort(u.Host)
	hubPort, _ := strconv.Atoi(portStr)

	p := New("127.0.0.1", 0, hubPort)
	if err := p.Start(); err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", p.ListenPort())

	// 1. HTTP forwarding + Host/Origin rewrite check
	req, _ := http.NewRequest(http.MethodGet, "http://"+proxyAddr+"/hello", nil)
	req.Header.Set("Origin", "http://192.168.1.50:18319")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP via proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "ok-from-hub" {
		t.Fatalf("unexpected body %q", string(body))
	}
	expectedLocal := fmt.Sprintf("localhost:%d", hubPort)
	if gotHost != expectedLocal {
		t.Fatalf("expected rewritten Host %q, got %q", expectedLocal, gotHost)
	}
	if gotOrigin != "http://"+expectedLocal {
		t.Fatalf("expected rewritten Origin %q, got %q", "http://"+expectedLocal, gotOrigin)
	}

	// 2. WebSocket forwarding check
	wsConn, _, err := websocket.DefaultDialer.Dial("ws://"+proxyAddr+"/ws", http.Header{
		"Origin": {"http://192.168.1.50:18319"},
	})
	if err != nil {
		t.Fatalf("WebSocket via proxy failed: %v", err)
	}
	defer wsConn.Close()
	if err := wsConn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, reply, err := wsConn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(string(reply), "echo:ping") {
		t.Fatalf("unexpected WS echo %q", string(reply))
	}
}
