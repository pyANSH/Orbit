// SPDX-License-Identifier: GPL-3.0-or-later

package ha

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"orbit/internal/wsclient"
)

// Home Assistant's WebSocket API (/api/websocket): authenticate with the token, subscribe to state_changed events and
// hand each new state over.

const wsPing = 30 * time.Second

// dialWS opens the WebSocket at path on the client's server.
func (c *Client) dialWS(ctx context.Context, path string) (*wsclient.Conn, error) {
	host := c.Base.Host
	port := c.Base.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[c.Base.Scheme]
		host = net.JoinHostPort(c.Base.Hostname(), port)
	}
	dial := c.dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 8 * time.Second}).DialContext
	}
	raw, err := dial(ctx, "tcp", host)
	if err != nil {
		return nil, fmt.Errorf("Home Assistant can't be reached: %w", err)
	}
	conn := raw
	if c.Base.Scheme == "https" {
		tc := tls.Client(raw, &tls.Config{ServerName: c.Base.Hostname(), NextProtos: []string{"http/1.1"}})
		if err := tc.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		conn = tc
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	} else {
		conn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	ws, err := wsclient.Handshake(conn, c.Base.Host, path)
	if err != nil {
		return nil, fmt.Errorf("Home Assistant: %w", err)
	}
	return ws, nil
}

// wsMsg is the part of Home Assistant's messages Orbit reads.
type wsMsg struct {
	ID      int    `json:"id"`
	Type    string `json:"type"`
	Success *bool  `json:"success"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Event *struct {
		EventType string `json:"event_type"`
		Data      struct {
			EntityID string  `json:"entity_id"`
			NewState *Entity `json:"new_state"`
		} `json:"data"`
	} `json:"event"`
}

// Watch connects to the WebSocket API, authenticates and calls onState with every state change (a nil entity: it was
// removed) until ctx ends or the connection fails. connected is called once the subscription is in place.
func (c *Client) Watch(ctx context.Context, connected func(), onState func(id string, e *Entity)) error {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	ws, err := c.dialWS(dctx, "/api/websocket")
	cancel()
	if err != nil {
		return err
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	read := func() (wsMsg, error) {
		ws.SetReadDeadline(time.Now().Add(2*wsPing + 10*time.Second))
		b, err := ws.ReadMessage()
		if err != nil {
			return wsMsg{}, err
		}
		var m wsMsg
		if err := json.Unmarshal(b, &m); err != nil {
			return wsMsg{}, fmt.Errorf("Home Assistant sent something unreadable: %w", err)
		}
		return m, nil
	}
	m, err := read()
	if err != nil {
		return err
	}
	if m.Type != "auth_required" {
		return errors.New("that address doesn't answer like Home Assistant")
	}
	if err := ws.WriteJSON(map[string]string{"type": "auth", "access_token": c.Token}); err != nil {
		return err
	}
	if m, err = read(); err != nil {
		return err
	}
	switch m.Type {
	case "auth_ok":
	case "auth_invalid":
		return ErrToken
	default:
		return fmt.Errorf("Home Assistant: %s", m.Type)
	}
	if err := ws.WriteJSON(map[string]any{"id": 1, "type": "subscribe_events", "event_type": "state_changed"}); err != nil {
		return err
	}
	pings := time.NewTicker(wsPing)
	defer pings.Stop()
	go func() {
		id := 2
		for {
			select {
			case <-ctx.Done():
				return
			case <-pings.C:
				if ws.WriteJSON(map[string]any{"id": id, "type": "ping"}) != nil {
					return
				}
				id++
			}
		}
	}()
	for {
		m, err := read()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		switch {
		case m.Type == "result" && m.ID == 1:
			if m.Success == nil || !*m.Success {
				msg := "the subscription was refused"
				if m.Error != nil {
					msg = m.Error.Message
				}
				return errors.New("Home Assistant: " + msg)
			}
			if connected != nil {
				connected()
			}
		case m.Type == "event" && m.Event != nil && m.Event.EventType == "state_changed":
			id := m.Event.Data.EntityID
			if ValidEntityID(id) {
				onState(id, m.Event.Data.NewState)
			}
		}
	}
}
