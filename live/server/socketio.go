package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// sioConn is the smallest Engine.IO v4 and Socket.IO v5 client that txAdmin's
// live console needs: websocket transport, default namespace, text events.
// Packet types are those of the Engine.IO protocol ("2" ping, "3" pong,
// "4" message) followed by the Socket.IO type ("0" connect, "2" event).
type sioConn struct {
	conn *websocket.Conn
	// silence is how long without any packet means the server is gone: its
	// ping interval plus its ping timeout.
	silence time.Duration
}

type sioEvent struct {
	name string
	args []json.RawMessage
}

// dialSocketIO connects and joins the default namespace. query is added to the
// handshake URL, which is where txAdmin takes the rooms from.
func dialSocketIO(ctx context.Context, base *url.URL, query url.Values, header http.Header) (*sioConn, error) {
	u := *base
	u.Scheme = map[string]string{"https": "wss"}[base.Scheme]
	if u.Scheme == "" {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(base.Path, "/") + "/socket.io/"
	q := url.Values{"EIO": {"4"}, "transport": {"websocket"}}
	for k, v := range query {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(4 << 20)
	c := &sioConn{conn: conn, silence: 45 * time.Second}
	open, err := c.read(ctx)
	if err != nil || !strings.HasPrefix(open, "0") {
		conn.CloseNow()
		return nil, fmt.Errorf("engine.io handshake failed")
	}
	var hello struct {
		PingInterval, PingTimeout int
	}
	if json.Unmarshal([]byte(open[1:]), &hello) == nil && hello.PingInterval > 0 {
		c.silence = time.Duration(hello.PingInterval+hello.PingTimeout) * time.Millisecond
	}
	if err := c.write(ctx, "40"); err != nil {
		conn.CloseNow()
		return nil, err
	}
	for {
		packet, err := c.read(ctx)
		if err != nil {
			conn.CloseNow()
			return nil, err
		}
		switch {
		case packet == "2":
			_ = c.write(ctx, "3")
		case strings.HasPrefix(packet, "40"):
			return c, nil
		case strings.HasPrefix(packet, "44"):
			conn.CloseNow()
			return nil, fmt.Errorf("the server refused the connection: %s", packet[2:])
		}
	}
}

func (c *sioConn) read(ctx context.Context) (string, error) {
	readCtx, cancel := context.WithTimeout(ctx, c.silence)
	defer cancel()
	_, data, err := c.conn.Read(readCtx)
	return string(data), err
}

func (c *sioConn) write(ctx context.Context, packet string) error {
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.conn.Write(writeCtx, websocket.MessageText, []byte(packet))
}

// emit sends an event with one string argument.
func (c *sioConn) emit(ctx context.Context, name, arg string) error {
	data, _ := json.Marshal([]string{name, arg})
	return c.write(ctx, "42"+string(data))
}

// next returns the next event, answering pings on the way. Packets of other
// types are ignored; a close or a Socket.IO disconnect ends it with an error.
func (c *sioConn) next(ctx context.Context) (sioEvent, error) {
	for {
		packet, err := c.read(ctx)
		if err != nil {
			return sioEvent{}, err
		}
		switch {
		case packet == "2":
			if err := c.write(ctx, "3"); err != nil {
				return sioEvent{}, err
			}
		case packet == "1" || strings.HasPrefix(packet, "41"):
			return sioEvent{}, fmt.Errorf("the server closed the connection")
		case strings.HasPrefix(packet, "44"):
			return sioEvent{}, fmt.Errorf("the server refused the connection: %s", packet[2:])
		case strings.HasPrefix(packet, "42"):
			// "42" may carry an acknowledgement id before the JSON array.
			body := strings.TrimLeft(packet[2:], "0123456789")
			var parts []json.RawMessage
			var name string
			if json.Unmarshal([]byte(body), &parts) != nil || len(parts) == 0 || json.Unmarshal(parts[0], &name) != nil {
				continue
			}
			return sioEvent{name: name, args: parts[1:]}, nil
		}
	}
}

func (c *sioConn) close() { c.conn.CloseNow() }
