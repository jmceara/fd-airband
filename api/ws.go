package api

import (
	"context"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// WebSocket plumbing shared by ws/spectrum, ws/audio and ws/events: one
// reader goroutine (client messages, pongs, close detection) and the
// route's loop as the only writer (gorilla allows one concurrent writer).
// The default Upgrader origin check refuses cross-site browser connections.

const (
	wsWriteWait = 5 * time.Second
	wsPongWait  = 60 * time.Second
	wsPingEvery = 25 * time.Second
	wsReadLimit = 4096
)

var upgrader = websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 16 << 10}

type wsConn struct {
	c    *websocket.Conn
	ctx  context.Context
	in   chan []byte // text messages from the client (latest few; extra dropped)
	ping *time.Ticker
}

// serveWS upgrades r and runs loop until it returns, the client goes away or
// the handler closes.
func (h *Handler) serveWS(w http.ResponseWriter, r *http.Request, loop func(*wsConn) error) {
	h.wsMu.Lock()
	if h.wsClosed {
		h.wsMu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "closing", "the receiver is shutting down")
		return
	}
	h.wg.Add(1)
	h.wsMu.Unlock()
	defer h.wg.Done()

	c, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // the upgrader already answered
	}
	ctx, cancel := context.WithCancel(h.ctx)
	ws := &wsConn{c: c, ctx: ctx, in: make(chan []byte, 4), ping: time.NewTicker(wsPingEvery)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		c.SetReadLimit(wsReadLimit)
		_ = c.SetReadDeadline(time.Now().Add(wsPongWait))
		c.SetPongHandler(func(string) error { return c.SetReadDeadline(time.Now().Add(wsPongWait)) })
		for {
			typ, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			_ = c.SetReadDeadline(time.Now().Add(wsPongWait))
			if typ == websocket.TextMessage {
				select {
				case ws.in <- msg:
				default:
				}
			}
		}
	}()
	err = loop(ws)
	ws.ping.Stop()
	if err == nil {
		_ = c.SetWriteDeadline(time.Now().Add(time.Second))
		_ = c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	}
	cancel()
	_ = c.Close()
	<-done
}

// write sends one message within wsWriteWait.
func (ws *wsConn) write(typ int, data []byte) error {
	_ = ws.c.SetWriteDeadline(time.Now().Add(wsWriteWait))
	return ws.c.WriteMessage(typ, data)
}

// writeJSON sends v as a text message.
func (ws *wsConn) writeJSON(v any) error {
	_ = ws.c.SetWriteDeadline(time.Now().Add(wsWriteWait))
	return ws.c.WriteJSON(v)
}

func (ws *wsConn) sendPing() error {
	return ws.c.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteWait))
}
