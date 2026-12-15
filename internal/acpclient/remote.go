package acpclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// remoteDialTimeout bounds the WebSocket handshake; the opening of the protocol has its own
// InitTimeout on top of it.
const remoteDialTimeout = 30 * time.Second

// startRemote dials an agent that already runs somewhere else and speaks ACP over a WebSocket: the
// same newline-delimited JSON-RPC a local agent speaks on stdio, carried by text frames. Nothing of
// ours runs on the agent's host, so there is no process to reap and no log to keep.
func startRemote(ctx context.Context, cfg Config) (transport, error) {
	endpoint := strings.TrimSpace(cfg.URL)
	if endpoint == "" {
		return transport{}, errors.New("no url to reach the agent")
	}
	dialer := websocket.Dialer{HandshakeTimeout: remoteDialTimeout}
	conn, resp, err := dialer.DialContext(ctx, endpoint, http.Header{})
	if err != nil {
		if resp != nil {
			return transport{}, fmt.Errorf("dial %s: %w (HTTP %s)", endpoint, err, resp.Status)
		}
		return transport{}, fmt.Errorf("dial %s: %w", endpoint, err)
	}
	// One frame is one message: refuse the ones rpcConn would refuse as a line anyway.
	conn.SetReadLimit(maxLine)
	stream := &wsStream{conn: conn}
	var once sync.Once
	return transport{
		in:     stream,
		out:    stream,
		stderr: func() string { return "" },
		close: func() {
			once.Do(func() { _ = conn.Close() })
		},
		wait: func() {},
	}, nil
}

// wsStream presents a WebSocket as the pair of byte streams rpcConn reads and writes: every frame
// is one line (one without a trailing newline gets one), and every line written goes out as one
// text frame. rpcConn reads on one goroutine and writes under a mutex, which is what a WebSocket
// wants: one reader, one writer.
type wsStream struct {
	conn *websocket.Conn
	rbuf []byte
	wbuf []byte
}

func (s *wsStream) Read(p []byte) (int, error) {
	for len(s.rbuf) == 0 {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			return 0, err
		}
		if len(data) == 0 {
			continue
		}
		s.rbuf = data
		if s.rbuf[len(s.rbuf)-1] != '\n' {
			s.rbuf = append(s.rbuf, '\n')
		}
	}
	n := copy(p, s.rbuf)
	s.rbuf = s.rbuf[n:]
	return n, nil
}

func (s *wsStream) Write(p []byte) (int, error) {
	s.wbuf = append(s.wbuf, p...)
	for {
		i := bytes.IndexByte(s.wbuf, '\n')
		if i < 0 {
			break
		}
		if err := s.conn.WriteMessage(websocket.TextMessage, s.wbuf[:i]); err != nil {
			return 0, err
		}
		s.wbuf = s.wbuf[i+1:]
	}
	return len(p), nil
}
