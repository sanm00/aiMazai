// Package feishu is the only package that knows lark-cli, recipient IDs or IM schemas.
package feishu

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"mazai/internal/bridge"
)

var (
	openID      = regexp.MustCompile(`^ou_[a-zA-Z0-9_-]{4,120}$`)
	profileName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)
)

type Client struct {
	bin     string
	bound   binding
	name    string
	refresh bool
}

func (*Client) Name() string { return "feishu" }
func (c *Client) cmd(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.bin, append([]string{"--profile", c.bound.Profile}, args...)...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

type user struct {
	ID         string `json:"open_id"`
	Name       string `json:"localized_name"`
	Email      string `json:"enterprise_email"`
	Department string
	External   bool  `json:"is_cross_tenant"`
	Active     *bool `json:"is_activated"`
}
type directory struct {
	Users []user
	More  bool `json:"has_more"`
}

func (d directory) resolve(t bridge.Target) (string, *bridge.Result) {
	if d.More {
		return "", bridge.Error("REFINE_RECIPIENT")
	}
	var matches []bridge.Candidate
	var id string
	for _, u := range d.Users {
		if u.External || !openID.MatchString(u.ID) || (u.Active != nil && !*u.Active) {
			continue
		}
		if u.Name != t.Name && !(strings.Contains(t.Name, "@") && strings.EqualFold(t.Name, u.Email)) {
			continue
		}
		if t.Department != "" && !strings.Contains(u.Department, t.Department) {
			continue
		}
		matches = append(matches, bridge.Candidate{Name: u.Name, Department: u.Department})
		id = u.ID
	}
	switch len(matches) {
	case 0:
		return "", bridge.Error("RECIPIENT_NOT_FOUND")
	case 1:
		return id, nil
	default:
		return "", &bridge.Result{Status: "error", Code: "AMBIGUOUS_RECIPIENT", Candidates: matches}
	}
}

const MaxFileBytes = 30_000_000

func (*Client) MaxFileBytes() int { return MaxFileBytes }

func (c *Client) recipient(ctx context.Context, t bridge.Target) (string, []string, *bridge.Result) {
	if c.Verify(ctx) != nil {
		if ctx.Err() != nil {
			return "", nil, bridge.Error("INTERRUPTED")
		}
		return "", nil, bridge.Error("IDENTITY_UNVERIFIED")
	}
	id := c.bound.Owner
	if t.Group == "" && t.Name == "me" {
		return id, nil, nil
	}
	var problem *bridge.Result
	var mentions []string
	if t.Group != "" {
		id, problem = c.group(ctx, t.Group)
		if problem == nil && len(t.Mentions) > 0 {
			mentions, problem = c.mentions(ctx, id, t.Mentions)
		}
	} else {
		var d directory
		if detail := c.run(ctx, "search", &d, nil, "contact", "+search-user", "--as", "user", "--query", t.Name, "--exclude-external-users", "--format", "json"); detail.Reason != "" {
			return "", nil, failure("SEARCH_FAILED", detail)
		}
		id, problem = d.resolve(t)
	}
	if problem != nil {
		return "", nil, problem
	}
	if c.Verify(ctx) != nil {
		if ctx.Err() != nil {
			return "", nil, bridge.Error("INTERRUPTED")
		}
		return "", nil, bridge.Error("IDENTITY_UNVERIFIED")
	}
	if t.Group == "" && id == c.bound.Owner && !t.OneWay {
		// The hub must authorize the original session before sending to self.
		return "", nil, bridge.Error("SELF_RECIPIENT")
	}
	return id, mentions, nil
}

// Use the resolved open ID so the owner's name and email behave like "me".
// Upload and delivery must use the same identity, with no fallback on failure.
func (c *Client) senderFor(id string) string {
	if id == c.bound.Owner {
		return "bot"
	}
	return "user"
}

func (c *Client) Send(parent context.Context, t bridge.Target, text, key string) (bridge.Receipt, *bridge.Result) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	if len(t.Mentions) > 0 {
		if t.Group == "" {
			return bridge.Receipt{}, bridge.Error("INVALID_MENTION")
		}
		if inlineMention.MatchString(text) {
			return bridge.Receipt{}, bridge.Error("INLINE_MENTION")
		}
	}
	id, mentions, problem := c.recipient(ctx, t)
	if problem != nil {
		return bridge.Receipt{}, problem
	}
	kind, content := messageContent(text, mentions...)
	return c.sendContent(ctx, id, kind, content, key)
}

// Resolve and verify before uploading. Stdin keeps file contents out of
// command arguments and avoids writing a second copy to a temporary file.
func (c *Client) SendFile(parent context.Context, t bridge.Target, file bridge.File, key string) (bridge.Receipt, *bridge.Result) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	if !file.Valid() || len(file.Data) > MaxFileBytes {
		return bridge.Receipt{}, bridge.Error("INVALID_FILE")
	}
	if len(t.Mentions) > 0 {
		return bridge.Receipt{}, bridge.Error("INVALID_MENTION")
	}
	id, _, problem := c.recipient(ctx, t)
	if problem != nil {
		return bridge.Receipt{}, problem
	}
	kind, field, prefix, stage := "file", "file_key", "file_", "upload"
	meta := map[string]string{"file_type": "stream", "file_name": file.Name}
	if inlineImage(file.Data) {
		kind, field, prefix, stage = "image", "image_key", "img_", "upload_image"
		meta = map[string]string{"image_type": "message"}
	}
	body, _ := json.Marshal(meta)
	var upload struct {
		FileKey  string `json:"file_key"`
		ImageKey string `json:"image_key"`
	}
	detail := c.run(ctx, stage, &upload, file.Data, "im", kind+"s", "create", "--as", c.senderFor(id), "--data", string(body), "--file", kind+"=-", "--format", "json")
	resource := upload.FileKey
	if kind == "image" {
		resource = upload.ImageKey
	}
	if detail.Reason == "" {
		detail.Reason = validateID(resource, prefix, field)
	}
	if detail.Reason != "" {
		return bridge.Receipt{}, failure("FILE_UPLOAD_FAILED", detail)
	}
	if ctx.Err() != nil {
		return bridge.Receipt{}, bridge.Error("INTERRUPTED")
	}
	if c.Verify(ctx) != nil {
		if parent.Err() != nil {
			return bridge.Receipt{}, bridge.Error("INTERRUPTED")
		}
		return bridge.Receipt{}, bridge.Error("IDENTITY_UNVERIFIED")
	}
	return c.sendContent(ctx, id, kind, map[string]string{field: resource}, key)
}

// The CLI reads JSON on stdin. Escaping HTML characters here would inflate
// code snippets up to sixfold before the channel applies its size limit.
func encodeContent(content any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(content)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func (c *Client) sendContent(ctx context.Context, id, kind string, content any, key string) (bridge.Receipt, *bridge.Result) {
	body := encodeContent(content)
	dest := "--user-id"
	if chatID.MatchString(id) {
		dest = "--chat-id"
	}
	var result struct {
		Message string `json:"message_id"`
		Chat    string `json:"chat_id"`
	}
	// Keep the local request handle out of the IM process and network.
	digest := sha256.Sum256([]byte("feishu:" + key))
	key = hex.EncodeToString(digest[:16])
	detail := c.run(ctx, "send_"+kind, &result, body, "im", "+messages-send", "--as", c.senderFor(id), dest, id, "--msg-type", kind, "--content", "-", "--idempotency-key", key, "--format", "json")
	if detail.Reason == "" {
		detail.Reason = validateID(result.Message, "om_", "message_id")
	}
	if detail.Reason == "" {
		detail.Reason = validateID(result.Chat, "oc_", "chat_id")
		if dest == "--chat-id" && result.Chat != id {
			detail.Reason = "invalid_chat_id"
		}
	}
	if detail.Reason != "" {
		return bridge.Receipt{}, failure("SEND_UNCONFIRMED", detail)
	}
	return bridge.Receipt{ID: result.Message, Chat: result.Chat, Image: kind == "image"}, nil
}

const eventKey = "im.message.receive_v1"

func parseEvent(line []byte) (bridge.Event, bool) {
	var e struct {
		Type, Content string
		Kind          string `json:"message_type"`
		SenderType    string `json:"sender_type"`
		Sender        string `json:"sender_id"`
		ID            string `json:"message_id"`
		Parent        string `json:"reply_to"`
		Chat          string `json:"chat_id"`
		ChatType      string `json:"chat_type"`
		Created       string `json:"create_time"`
		Updated       string `json:"update_time"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != eventKey || e.ChatType != "p2p" || e.SenderType != "user" || e.Kind != "text" ||
		!strings.HasPrefix(e.ID, "om_") || !strings.HasPrefix(e.Parent, "om_") || !strings.HasPrefix(e.Chat, "oc_") || (e.Updated != "" && e.Updated != e.Created) {
		return bridge.Event{}, false
	}
	return bridge.Event{ID: e.ID, Parent: e.Parent, Chat: e.Chat, Sender: e.Sender, Text: e.Content}, true
}

func (c *Client) Listen(parent context.Context, ready func(), receive func(bridge.Event)) error {
	const key = eventKey
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := c.cmd(ctx, "event", "consume", key, "--as", "bot")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Lark uses stdin EOF for graceful shutdown. Keep the pipe open.
	cmd.Cancel = stdin.Close
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); cmd.Wait() }()
	marked := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stderr)
		started := false
		for sc.Scan() {
			if !started && strings.Contains(sc.Text(), "[event] ready event_key="+key) {
				close(marked)
				started = true
			}
		}
		if !started || sc.Err() != nil {
			cancel()
		}
	}()
	select {
	case <-marked:
		ready()
	case <-ctx.Done():
		return errors.New("飞书订阅失败，请检查登录状态、钥匙串和事件权限")
	case <-time.After(30 * time.Second):
		return errors.New("飞书订阅就绪超时")
	}
	stop := context.AfterFunc(ctx, func() { stdout.Close() })
	defer stop()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if e, ok := parseEvent(sc.Bytes()); ok {
			receive(e)
		}
	}
	return errors.New("飞书订阅中断，服务已停止，请检查 lark-cli 后重新启动")
}
