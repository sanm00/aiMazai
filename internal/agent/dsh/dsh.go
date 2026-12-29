// Package dsh speaks to the plugin inside the local DeepSeek Harness Desktop.
// Each connection is pinned to one existing Agent object for its lifetime.
package dsh

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"mazai/internal/agent"
)

const (
	VerifyPath = "/dsh/v1/verify"
	protocol   = 1
)

var errBridge = errors.New("DSH bridge unavailable")

// A local socket alone must not expose an unrestricted session API. The plugin
// redeems each ticket exactly once through the live service's private socket.
// Tickets are bound to a session, never put on disk or sent to the CLI.
type Adapter struct {
	tickets sync.Map
}

type request struct {
	Version int
	Op      string
	Session string       `json:",omitempty"`
	Ticket  string       `json:",omitempty"`
	Input   *agent.Input `json:",omitempty"`
	QueueID string       `json:",omitempty"`
}

type response struct {
	Version  int
	OK       bool
	Instance string
	Snapshot *agent.Snapshot
	Item     *agent.Submission
}

func (a *Adapter) Verify(w http.ResponseWriter, r *http.Request) {
	var req request
	if r.Method == http.MethodPost && json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) == nil &&
		req.Version == protocol && req.Op == "open" && a.tickets.CompareAndDelete(req.Ticket, req.Session) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, "denied", http.StatusForbidden)
}

type session struct {
	conn     net.Conn
	scan     *bufio.Scanner
	instance string
}

func dial(ctx context.Context) (*session, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errBridge
	}
	dir := filepath.Join(home, ".mazai")
	path := filepath.Join(dir, "dsh.sock")
	for file, kind := range map[string]os.FileMode{dir: os.ModeDir, path: os.ModeSocket} {
		st, e := os.Lstat(file)
		if e != nil || st.Mode().Type() != kind || st.Mode().Perm()&0077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
			return nil, errBridge
		}
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, errBridge
	}
	scan := bufio.NewScanner(conn)
	scan.Buffer(nil, 64<<20)
	return &session{conn: conn, scan: scan}, nil
}

// Probe reports plugin availability without selecting a session or starting Mazai.
func Probe() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s, err := dial(ctx)
	if err != nil {
		return false
	}
	defer s.Close()
	_, err = s.call(ctx, request{Op: "ping"})
	return err == nil
}

func (a *Adapter) Open(ctx context.Context, id string) (agent.Session, error) {
	s, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		s.Close()
		return nil, errBridge
	}
	key := hex.EncodeToString(nonce[:])
	a.tickets.Store(key, id)
	defer a.tickets.Delete(key)
	r, err := s.call(ctx, request{Op: "open", Session: id, Ticket: key})
	if _, unused := a.tickets.Load(key); err != nil || unused || r.Instance == "" {
		s.Close()
		return nil, errBridge
	}
	s.instance = r.Instance
	return s, nil
}

func (s *session) Close() { s.conn.Close() }

// Session calls are serialized by the Hub. A broken stream cannot be resumed
// or replayed. The plugin also drops its own pending input on socket loss.
func (s *session) call(ctx context.Context, req request) (response, error) {
	var res response
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	req.Version = protocol
	stop := context.AfterFunc(ctx, s.Close)
	defer stop()
	if s.conn.SetDeadline(time.Now().Add(12*time.Second)) != nil ||
		json.NewEncoder(s.conn).Encode(req) != nil || !s.scan.Scan() ||
		json.Unmarshal(s.scan.Bytes(), &res) != nil || res.Version != protocol || !res.OK ||
		(s.instance != "" && s.instance != res.Instance) {
		s.Close()
		return response{}, errBridge
	}
	return res, nil
}

func (s *session) Read(ctx context.Context) (agent.Snapshot, error) {
	r, e := s.call(ctx, request{Op: "read"})
	if e != nil || r.Snapshot == nil || r.Snapshot.Turn == "" || !filepath.IsAbs(r.Snapshot.Project) ||
		len(r.Snapshot.Inputs) == 0 {
		return agent.Snapshot{}, errBridge
	}
	r.Snapshot.Instance = s.instance
	return *r.Snapshot, nil
}

func (s *session) Submit(ctx context.Context, in agent.Input) (string, error) {
	r, e := s.call(ctx, request{Op: "submit", Input: &in})
	if e != nil || r.Item == nil || r.Item.QueueID == "" || r.Item.Input != in {
		return "", errBridge
	}
	return r.Item.QueueID, nil
}

func (s *session) Withdraw(ctx context.Context, sub agent.Submission) error {
	_, e := s.call(ctx, request{Op: "withdraw", QueueID: sub.QueueID, Input: &sub.Input})
	return e
}
