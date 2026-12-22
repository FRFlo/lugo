package nui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/FRFlo/lugo/live"
)

// maxMessage bounds one DevTools message. A full-screen PNG arrives base64
// encoded in a single reply.
const maxMessage = 64 << 20

// writeTimeout bounds one send. Sends use the connection's own context so that
// a caller giving up never closes the socket under the other callers.
const writeTimeout = 10 * time.Second

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string { return fmt.Sprintf("devtools: %s (%d)", e.Message, e.Code) }

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type cdpRequest struct {
	ID        int64  `json:"id"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// conn is a DevTools protocol client over one WebSocket. Events are delivered
// in order from the reader goroutine, so handlers must never wait for a reply.
type conn struct {
	ws      *websocket.Conn
	life    context.Context
	cancel  context.CancelFunc
	next    atomic.Int64
	onEvent func(session, method string, params json.RawMessage)

	mu      sync.Mutex
	pending map[int64]chan cdpMessage
	err     error
	done    chan struct{}
}

// dial connects without an Origin header: Chromium refuses WebSocket clients
// whose Origin is not allowed by --remote-allow-origins.
func dial(ctx, life context.Context, wsURL string, onEvent func(string, string, json.RawMessage)) (*conn, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(maxMessage)
	life, cancel := context.WithCancel(life)
	c := &conn{ws: ws, life: life, cancel: cancel, onEvent: onEvent, pending: map[int64]chan cdpMessage{}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *conn) read() {
	var err error
	for {
		var data []byte
		if _, data, err = c.ws.Read(c.life); err != nil {
			break
		}
		var m cdpMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		} else if m.Method != "" && c.onEvent != nil {
			c.onEvent(m.SessionID, m.Method, m.Params)
		}
	}
	c.mu.Lock()
	c.err = live.Errorf(live.CodeUnavailable, "the DevTools connection closed: %v", err)
	close(c.done)
	c.mu.Unlock()
	c.ws.CloseNow()
}

func (c *conn) closed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *conn) close() {
	c.cancel()
	c.ws.CloseNow()
}

// call sends a command to a session ("" is the connection's own target) and
// decodes the reply into out, which may be nil.
func (c *conn) call(ctx context.Context, session, method string, params, out any) error {
	id := c.next.Add(1)
	reply := make(chan cdpMessage, 1)
	c.mu.Lock()
	if c.err != nil {
		defer c.mu.Unlock()
		return c.err
	}
	c.pending[id] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	data, err := json.Marshal(cdpRequest{ID: id, Method: method, Params: params, SessionID: session})
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(c.life, writeTimeout)
	defer cancel()
	if err := c.ws.Write(writeCtx, websocket.MessageText, data); err != nil {
		return live.Errorf(live.CodeUnavailable, "send %s: %v", method, err)
	}
	select {
	case m := <-reply:
		if m.Error != nil {
			return m.Error
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-c.done:
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
