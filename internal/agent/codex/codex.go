// Package codex uses only the local App Server's read and queue methods.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mazai/internal/agent"
)

type Adapter struct{ binDir string }

func (a Adapter) WithBinDir(dir string) agent.Adapter {
	a.binDir = dir
	return a
}

// The CLI and the service may have been launched by different hosts.
func BinDir() string {
	path, err := exec.LookPath("codex")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Dir(path)
}

var threadID = regexp.MustCompile("^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$")
var errProtocol = errors.New("codex protocol unavailable")

type session struct {
	id     string
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
	seq    int
}

func (a Adapter) Open(ctx context.Context, id string) (agent.Session, error) {
	if !threadID.MatchString(id) {
		return nil, errProtocol
	}
	return a.open(ctx, id)
}

const PluginID = "mazai@mazai-local"

// Installation and hook trust are separate Codex decisions. Only read trust.
func HookStatus(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	home, err := os.UserHomeDir()
	if err != nil {
		return "unknown"
	}
	s, err := (Adapter{}).open(ctx, "")
	if err != nil {
		return "unknown"
	}
	defer s.Close()
	var result struct {
		Data []struct {
			Hooks []struct {
				PluginID, EventName, TrustStatus string
				Enabled                          bool
			}
		}
	}
	if s.call(ctx, "hooks/list", params{"cwds": []string{home}}, &result) != nil {
		return "unknown"
	}
	for _, group := range result.Data {
		for _, hook := range group.Hooks {
			if hook.PluginID == PluginID && hook.EventName == "userPromptSubmit" {
				if !hook.Enabled {
					return "disabled"
				}
				switch hook.TrustStatus {
				case "trusted", "managed":
					return "ready"
				case "untrusted", "modified":
					return "review_required"
				default:
					return "unknown"
				}
			}
		}
	}
	return "uninitialized"
}

func (a Adapter) open(ctx context.Context, id string) (*session, error) {
	dir := a.binDir
	if dir == "" {
		dir = BinDir()
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsRune(dir, os.PathListSeparator) {
		return nil, errProtocol
	}
	cmd := exec.Command(filepath.Join(dir, "codex"), "app-server", "--listen", "stdio://")
	if id == "" {
		cmd.Dir, _ = os.UserHomeDir()
		if v := os.Getenv("CODEX_HOME"); filepath.IsAbs(v) {
			cmd.Env = append(cmd.Env, "CODEX_HOME="+v)
		}
	}
	// npm's codex launcher may also need the adjacent node executable.
	path := dir
	if inherited := os.Getenv("PATH"); inherited != "" {
		path += string(os.PathListSeparator) + inherited
	}
	cmd.Env = append(cmd.Env, "PATH="+path)
	for _, key := range []string{"HOME", "USER", "LOGNAME", "LANG", "TMPDIR"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	var err error
	s := &session{id: id, cmd: cmd}
	if s.input, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		s.input.Close()
		return nil, err
	}
	s.output = bufio.NewScanner(out)
	s.output.Buffer(nil, 64<<20)
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	err = s.call(ctx, "initialize", params{"clientInfo": params{"name": "mazai", "version": "1.3.0"}, "capabilities": params{"experimentalApi": true}}, nil)
	if err == nil {
		err = json.NewEncoder(s.input).Encode(params{"method": "initialized"})
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *session) Close() {
	s.input.Close()
	timer := time.AfterFunc(2*time.Second, func() { s.cmd.Process.Kill() })
	defer timer.Stop()
	s.cmd.Wait()
}

type params map[string]any

// Never replay an RPC after a timeout. Close this transport and let the
// connection owner attempt cleanup on a fresh transport when necessary.
func (s *session) call(ctx context.Context, method string, p params, dest any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { s.cmd.Process.Kill() })
	defer stop()
	if method != "initialize" && s.id != "" {
		p["threadId"] = s.id
	}
	s.seq++
	if err := json.NewEncoder(s.input).Encode(params{"id": s.seq, "method": method, "params": p}); err != nil {
		return errProtocol
	}
	for s.output.Scan() {
		var msg struct {
			ID            int
			Method        string
			Result, Error json.RawMessage
		}
		if json.Unmarshal(s.output.Bytes(), &msg) != nil {
			return errProtocol
		}
		if msg.Method != "" || msg.ID != s.seq {
			continue
		}
		if msg.Error != nil || len(msg.Result) == 0 || string(msg.Result) == "null" {
			return errProtocol
		}
		if dest != nil {
			return json.Unmarshal(msg.Result, dest)
		}
		return nil
	}
	return errProtocol
}

type part struct {
	Type, Text string
	Elements   []json.RawMessage `json:"text_elements"`
}

// Mazai only submits one plain text part. Never match a partial or rich input.
func plainInput(id string, raw json.RawMessage) agent.Input {
	var parts []part
	in := agent.Input{ClientID: id}
	if json.Unmarshal(raw, &parts) == nil && len(parts) == 1 && parts[0].Type == "text" && len(parts[0].Elements) == 0 {
		in.Text = parts[0].Text
	}
	return in
}

type queued struct {
	ID, ClientUserMessageID string
	Input                   json.RawMessage
}

func (q queued) submission() agent.Submission {
	return agent.Submission{QueueID: q.ID, Input: plainInput(q.ClientUserMessageID, q.Input)}
}

func (s *session) queue(ctx context.Context) ([]queued, error) {
	var res struct{ Data []queued }
	if err := s.call(ctx, "thread/queue/list", params{}, &res); err != nil || res.Data == nil {
		return nil, errProtocol
	}
	return res.Data, nil
}

type item struct {
	Type, ID, ClientID, Text, Phase, Delivery string
	Content                                   json.RawMessage
	Questions                                 []struct{ Title string }
}
type turn struct {
	ID, Status string
	Items      []item
}

// Codex encodes a question's tool name, call ID and index as a JSON string.
// Track only questions already seen in this turn, never across snapshots.
type pendingQuestions map[string]string

func (pending pendingQuestions) add(it item) {
	if it.ID == "" || it.Delivery != "async" {
		return
	}
	for i, q := range it.Questions {
		key, _ := json.Marshal([]any{"request_user_input_async", it.ID, i})
		pending[string(key)] = q.Title
	}
}

// A plain steer must still trigger local takeover. Match the entire structured
// reply against outstanding questions before consuming any of them.
func (pending pendingQuestions) consume(text string) bool {
	if len(pending) == 0 {
		return false
	}
	body, ok := strings.CutPrefix(strings.TrimSpace(text), "<send_user_message_question_reply>")
	if !ok {
		return false
	}
	body, ok = strings.CutSuffix(body, "</send_user_message_question_reply>")
	if !ok {
		return false
	}
	var replies []struct{ QuestionItemID, Question, Answer string }
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(&replies) != nil || len(replies) == 0 || dec.Decode(new(any)) != io.EOF {
		return false
	}
	seen := make(map[string]bool)
	for _, r := range replies {
		title, found := pending[r.QuestionItemID]
		if !found || seen[r.QuestionItemID] || title != r.Question || r.Answer == "" {
			return false
		}
		seen[r.QuestionItemID] = true
	}
	for key := range seen {
		delete(pending, key)
	}
	return true
}

func (s *session) Read(ctx context.Context) (agent.Snapshot, error) {
	var snap agent.Snapshot
	var meta struct{ Thread struct{ ID, Cwd string } }
	if err := s.call(ctx, "thread/read", params{"includeTurns": false}, &meta); err != nil || meta.Thread.ID != s.id {
		return snap, errProtocol
	}
	// The newest two turns suffice to detect skipped input. Never request
	// full conversation history, including when reconnecting after cleanup.
	var page struct{ Data []turn }
	if err := s.call(ctx, "thread/turns/list", params{"sortDirection": "desc", "limit": 2, "itemsView": "full"}, &page); err != nil || len(page.Data) == 0 || page.Data[0].ID == "" {
		return snap, errProtocol
	}
	last := page.Data[0]
	snap.Project, snap.Turn, snap.Status = meta.Thread.Cwd, last.ID, last.Status
	if len(page.Data) > 1 {
		snap.Previous = page.Data[1].ID
	}
	var explicit bool
	pending := make(pendingQuestions)
	for i, it := range last.Items {
		switch it.Type {
		case "userMessage":
			in := plainInput(it.ClientID, it.Content)
			if len(snap.Inputs) == 0 || !pending.consume(in.Text) {
				snap.Inputs = append(snap.Inputs, in)
			}
		case "agentMessage":
			// Mid-turn questions and updates can also have phase=final_answer.
			// They neither close a live turn nor qualify for delivery.
			if it.Delivery == "async" || len(it.Questions) > 0 {
				pending.add(it)
				continue
			}
			// Codex allows a null phase. Only trust unmarked text at the end of a completed turn.
			if it.Phase == "final_answer" {
				explicit = true
				snap.Final = it.Text
			} else if !explicit && it.Phase == "" && last.Status == "completed" && i == len(last.Items)-1 {
				snap.Final = it.Text
			}
		}
	}
	q, err := s.queue(ctx)
	for _, v := range q {
		snap.Queue = append(snap.Queue, v.submission())
	}
	return snap, err
}

func (s *session) Submit(ctx context.Context, in agent.Input) (string, error) {
	var res struct{ QueuedSubmission queued }
	err := s.call(ctx, "thread/queue/add", params{"clientUserMessageId": in.ClientID, "input": []params{{"type": "text", "text": in.Text}}}, &res)
	sub := res.QueuedSubmission.submission()
	if err != nil || sub.QueueID == "" || sub.Input != in {
		return "", errProtocol
	}
	return sub.QueueID, nil
}

func (s *session) Withdraw(ctx context.Context, sub agent.Submission) error {
	q, err := s.queue(ctx)
	if err != nil {
		return err
	}
	// A lost add response has no queue ID. Reconcile only a single exact
	// client ID and content match. Never replay an uncertain submission.
	if sub.QueueID == "" && len(q) == 1 {
		sub.QueueID = q[0].ID
	}
	for _, v := range q {
		if sub.QueueID == "" || v.submission() != sub {
			continue
		}
		var res struct{ Deleted bool }
		if s.call(ctx, "thread/queue/delete", params{"queuedSubmissionId": v.ID}, &res) != nil || !res.Deleted {
			return errProtocol
		}
		return nil
	}
	return nil
}
