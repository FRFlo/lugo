// Package agent connects a second computer. "lugo --live-agent" serves only the
// Local actions (game and NUI control) over HTTP, and the main Lugo forwards
// them there. The agent never accepts a request without the shared token and
// never listens on a network interface without TLS.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// MinTokenLength is the shortest accepted shared token.
const MinTokenLength = 32

const (
	maxRequestBody = 1 << 20
	maxEventWait   = 25 * time.Second
	maxEvents      = 500
)

// Options configure the listening agent.
type Options struct {
	Addr     string
	Token    string
	CertFile string
	KeyFile  string
}

// Check validates the options without opening anything.
func (o Options) Check() error {
	if len(o.Token) < MinTokenLength {
		return fmt.Errorf("the agent token must be at least %d characters", MinTokenLength)
	}
	if (o.CertFile == "") != (o.KeyFile == "") {
		return errors.New("--tls-cert and --tls-key must be given together")
	}
	host, _, err := net.SplitHostPort(o.Addr)
	if err != nil {
		return fmt.Errorf("invalid listen address: %w", err)
	}
	if o.CertFile == "" && !live.IsLoopback(host) {
		return errors.New("refusing to listen on a network interface without TLS: use a loopback address (with an SSH tunnel) or --tls-cert and --tls-key")
	}
	return nil
}

// Run serves env's Local actions until ctx ends. It reports the bound address
// on ready, which allows listening on port 0.
func Run(ctx context.Context, env *live.Env, options Options, ready func(net.Addr)) error {
	if err := options.Check(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", options.Addr)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           Handler(env, options.Token),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	if ready != nil {
		ready(listener.Addr())
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			server.Close()
		}
	}()
	if options.CertFile != "" {
		err = server.ServeTLS(listener, options.CertFile, options.KeyFile)
	} else {
		err = server.Serve(listener)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type callRequest struct {
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args"`
}

type callResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	// PNG carries the image of a result that has one.
	PNG   []byte      `json:"png,omitempty"`
	Error *live.Error `json:"error,omitempty"`
}

// EventsResponse is the answer of GET /v1/events.
type EventsResponse struct {
	Cursor  uint64       `json:"cursor"`
	Boot    string       `json:"boot"`
	Dropped bool         `json:"dropped,omitempty"`
	Entries []live.Entry `json:"entries"`
}

// Handler serves the agent API for the Local actions registered in env.
func Handler(env *live.Env, token string) http.Handler {
	local := map[string]bool{}
	for _, action := range env.Registry.Actions() {
		local[action.Name] = action.Local
	}
	boot := make([]byte, 8)
	_, _ = rand.Read(boot)
	h := &handler{env: env, local: local, boot: hex.EncodeToString(boot), token: sha256.Sum256([]byte(token))}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/call", h.auth(h.call))
	mux.HandleFunc("GET /v1/events", h.auth(h.events))
	mux.HandleFunc("POST /v1/stop", h.auth(h.stop))
	mux.HandleFunc("POST /v1/resume", h.auth(h.resume))
	return mux
}

type handler struct {
	env   *live.Env
	local map[string]bool
	boot  string
	token [sha256.Size]byte
}

func (h *handler) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(value))
		// Hashing first makes the comparison independent of the token length.
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(got[:], h.token[:]) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *handler) call(w http.ResponseWriter, r *http.Request) {
	var request callRequest
	body := http.MaxBytesReader(w, r.Body, maxRequestBody)
	if err := json.NewDecoder(body).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, callResponse{Error: live.Errorf(live.CodeInvalid, "malformed request")})
		return
	}
	// The agent exposes only what runs where the game runs.
	if !h.local[request.Action] {
		writeJSON(w, http.StatusOK, callResponse{Error: live.Errorf(live.CodeNotAllowed, "action %q is not served by this agent", request.Action)})
		return
	}
	result, err := h.env.Registry.Call(r.Context(), request.Action, request.Args)
	if err != nil {
		writeJSON(w, http.StatusOK, callResponse{Error: live.AsError(err)})
		return
	}
	response := callResponse{OK: true}
	if response.Result, err = json.Marshal(result); err != nil {
		writeJSON(w, http.StatusOK, callResponse{Error: live.Errorf(live.CodeFailed, "the result cannot be encoded")})
		return
	}
	if image, ok := result.(interface{ ImagePNG() ([]byte, error) }); ok {
		if response.PNG, err = image.ImagePNG(); err != nil {
			writeJSON(w, http.StatusOK, callResponse{Error: live.AsError(err)})
			return
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	response := EventsResponse{Boot: h.boot, Entries: []live.Entry{}}
	timeline := h.env.Timeline
	query := r.URL.Query()
	// Without a cursor the caller wants to follow from now on.
	cursor, err := strconv.ParseUint(query.Get("cursor"), 10, 64)
	if err != nil {
		response.Cursor = timeline.Cursor()
		writeJSON(w, http.StatusOK, response)
		return
	}
	wait, _ := strconv.Atoi(query.Get("waitMs"))
	ctx, cancel := context.WithTimeout(r.Context(), min(time.Duration(max(wait, 0))*time.Millisecond, maxEventWait))
	defer cancel()
	_, _ = timeline.Wait(ctx, cursor, nil)
	response.Entries, response.Cursor, response.Dropped = timeline.Since(cursor, nil, maxEvents)
	if response.Entries == nil {
		response.Entries = []live.Entry{}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) stop(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(&request)
	h.env.Registry.Stop(request.Reason)
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (h *handler) resume(w http.ResponseWriter, _ *http.Request) {
	h.env.Registry.Resume()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": false})
}
