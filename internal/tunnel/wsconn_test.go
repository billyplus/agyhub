package tunnel

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

func TestWSNetConnWithYamuxMultiplexing(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

	serverSessCh := make(chan *yamux.Session, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade failed: %v", err)
			return
		}
		sess, err := yamux.Client(WrapWSConn(ws), DefaultYamuxConfig())
		if err != nil {
			t.Errorf("yamux client failed: %v", err)
			return
		}
		serverSessCh <- sess
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	agentSess, err := yamux.Server(WrapWSConn(agentWS), DefaultYamuxConfig())
	if err != nil {
		t.Fatalf("yamux server failed: %v", err)
	}
	defer agentSess.Close()

	serverSess := <-serverSessCh
	defer serverSess.Close()

	// Echo server on agent side over yamux streams
	go func() {
		for {
			stream, err := agentSess.Accept()
			if err != nil {
				return
			}
			go func() {
				defer stream.Close()
				_, _ = io.Copy(stream, stream)
			}()
		}
	}()

	// Open multiple concurrent streams from server side and verify payload integrity
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			stream, err := serverSess.Open()
			if err != nil {
				t.Errorf("open stream %d failed: %v", idx, err)
				return
			}
			defer stream.Close()

			payload := bytes.Repeat([]byte{byte('a' + idx)}, 32*1024)
			go func() {
				_, _ = stream.Write(payload)
			}()

			got := make([]byte, len(payload))
			if _, err := io.ReadFull(stream, got); err != nil {
				t.Errorf("read stream %d failed: %v", idx, err)
				return
			}
			if !bytes.Equal(got, payload) {
				t.Errorf("stream %d payload mismatch", idx)
			}
		}(i)
	}
	wg.Wait()
}
