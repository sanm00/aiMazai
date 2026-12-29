package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mazai/internal/agent"
)

type input struct{ bytes.Buffer }

func (*input) Close() error { return nil }

func fake(responses ...string) (*session, *input) {
	in := new(input)
	return &session{id: "existing", input: in, output: bufio.NewScanner(strings.NewReader(strings.Join(responses, "\n")))}, in
}

func TestReadAndQueueProtocol(t *testing.T) {
	s, in := fake(
		`{"id":1,"result":{"thread":{"id":"existing","cwd":"/test"}}}`,
		`{"method":"thread/status/changed"}`,
		`{"id":2,"result":{"data":[{"id":"new","status":"completed","items":[{"type":"userMessage","clientId":"mine","content":[{"type":"text","text":"hello","text_elements":[]}]},{"type":"agentMessage","phase":"commentary","text":"not for IM"},{"type":"agentMessage","phase":"final_answer","text":"exact\n"},{"type":"commandExecution","text":"private"}]},{"id":"prev"}]}}`,
		`{"id":3,"result":{"data":[]}}`,
		`{"id":4,"result":{"queuedSubmission":{"id":"q1","clientUserMessageId":"id2","input":[{"type":"text","text":"line one\n\"quoted\""}]}}}`,
		`{"id":5,"result":{"data":[{"id":"q0","clientUserMessageId":"foreign"},{"id":"q1","clientUserMessageId":"id2","input":[{"type":"text","text":"line one\n\"quoted\""}]}]}}`,
		`{"id":6,"result":{"deleted":true}}`)
	ctx := context.Background()
	snap, err := s.Read(ctx)
	if err != nil || snap.Previous != "prev" || snap.Turn != "new" || snap.Final != "exact\n" || snap.Inputs[0] != (agent.Input{ClientID: "mine", Text: "hello"}) {
		t.Fatal(snap, err)
	}
	const text = "line one\n\"quoted\""
	msg := agent.Input{ClientID: "id2", Text: text}
	id, err := s.Submit(ctx, msg)
	if err != nil || id != "q1" {
		t.Fatal(id, err)
	}
	if err := s.Withdraw(ctx, agent.Submission{QueueID: id, Input: msg}); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(in)
	for _, want := range []string{"thread/read", "thread/turns/list", "thread/queue/list", "thread/queue/add", "thread/queue/list", "thread/queue/delete"} {
		var m struct {
			Method string
			Params struct {
				ThreadID, ClientUserMessageID, QueuedSubmissionID string
				Input                                             []struct{ Text string }
			}
		}
		if err := d.Decode(&m); err != nil || m.Method != want || m.Params.ThreadID != "existing" {
			t.Fatal(m, err)
		}
		if want == "thread/queue/add" && (m.Params.ClientUserMessageID != "id2" || m.Params.Input[0].Text != text) {
			t.Fatal(m)
		}
		if want == "thread/queue/delete" && m.Params.QueuedSubmissionID != "q1" {
			t.Fatal(m)
		}
	}
	if d.More() {
		t.Fatal("unexpected extra call")
	}
}
func TestMissingOrWrongThreadFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, line := range []string{`{"id":1,"error":{"code":-32600}}`, `{"id":1,"result":{"thread":{"id":"other"}}}`, ""} {
		s, in := fake(line)
		if _, err := s.Read(ctx); err == nil || strings.Count(in.String(), "method") != 1 {
			t.Fatal("unexpected fallback")
		}
	}
	if _, err := (Adapter{}).Open(ctx, "latest"); err == nil {
		t.Fatal()
	}
	s, _ := fake(`{"id":1,"result":{"queuedSubmission":{"id":"q1","clientUserMessageId":"someone-else"}}}`)
	if _, err := s.Submit(ctx, agent.Input{ClientID: "mine", Text: "data"}); err == nil {
		t.Fatal("accepted mismatched receipt")
	}
}

func TestFinalAnswerSelection(t *testing.T) {
	const unmarked = `{"type":"agentMessage","phase":null,"text":"unmarked"}`
	const final = `{"type":"agentMessage","phase":"final_answer","text":"final"}`
	for _, tc := range []struct{ name, status, items, want string }{
		{"unmarked", "completed", unmarked, "unmarked"},
		{"reasoning", "completed", `{"type":"reasoning","content":["ignored"]},` + final, "final"},
		{"active", "interrupted", unmarked, ""},
		{"tool follows", "completed", unmarked + `,{"type":"commandExecution"}`, ""},
		{"commentary follows", "completed", unmarked + `,{"type":"agentMessage","phase":"commentary","text":"working"}`, ""},
		{"prefer explicit", "completed", final + "," + unmarked, "final"},
		{"partial", "completed", `{"type":"agentMessage","phase":"partial_answer","text":"partial"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := fake(`{"id":1,"result":{"thread":{"id":"existing"}}}`, `{"id":2,"result":{"data":[{"id":"turn","status":"`+tc.status+`","items":[`+tc.items+`]}]}}`, `{"id":3,"result":{"data":[]}}`)
			v, err := s.Read(context.Background())
			if err != nil || v.Final != tc.want {
				t.Fatalf("final=%q want %q, err=%v", v.Final, tc.want, err)
			}
		})
	}
}

func TestWithdrawPreservesLocalChanges(t *testing.T) {
	want := agent.Submission{QueueID: "q", Input: agent.Input{ClientID: "mine", Text: "original"}}
	for _, q := range []string{
		`{"id":"q","clientUserMessageId":"other","input":[{"type":"text","text":"original"}]}`,
		`{"id":"q","clientUserMessageId":"mine","input":[{"type":"text","text":"edited"}]}`,
		`{"id":"other","clientUserMessageId":"mine","input":[{"type":"text","text":"original"}]}`,
		`{"id":"q","clientUserMessageId":"mine","input":[{"type":"text","text":"original"},{"type":"image"}]}`,
	} {
		s, in := fake(`{"id":1,"result":{"data":[` + q + `]}}`)
		if err := s.Withdraw(context.Background(), want); err != nil || strings.Contains(in.String(), "queue/delete") {
			t.Errorf("tried to withdraw changed input %s", q)
		}
	}
}

func TestWithdrawAfterLostReceipt(t *testing.T) {
	const entry = `{"id":"q","clientUserMessageId":"mine","input":[{"type":"text","text":"original"}]}`
	for _, tc := range []struct {
		items   string
		deleted bool
	}{
		{entry, true}, {entry + "," + entry, false}, {strings.Replace(entry, "original", "edited", 1), false},
	} {
		s, in := fake(`{"id":1,"result":{"data":[`+tc.items+`]}}`, `{"id":2,"result":{"deleted":true}}`)
		sub := agent.Submission{Input: agent.Input{ClientID: "mine", Text: "original"}}
		if err := s.Withdraw(context.Background(), sub); err != nil || strings.Contains(in.String(), "queue/delete") != tc.deleted {
			t.Fatal(tc, err)
		}
	}
}

func TestMidTurnConfirmation(t *testing.T) {
	const start = `{"type":"userMessage","clientId":"local","content":[{"type":"text","text":"work"}]}`
	const question = `{"type":"agentMessage","id":"call_1","phase":"final_answer","delivery":"async","questions":[{"title":"Proceed?"}],"text":"Proceed?"}`
	const update = `{"type":"agentMessage","phase":"final_answer","delivery":"async","text":"working"}`
	const answer = `<send_user_message_question_reply>
[{"questionItemId":"[\"request_user_input_async\",\"call_1\",0]","question":"Proceed?","answer":"yes"}]
</send_user_message_question_reply>
`
	user := func(text string) string {
		raw, _ := json.Marshal(text)
		return `{"type":"userMessage","clientId":"extra","content":[{"type":"text","text":` + string(raw) + `}]}`
	}
	read := func(t *testing.T, status string, items ...string) agent.Snapshot {
		t.Helper()
		s, _ := fake(`{"id":1,"result":{"thread":{"id":"existing"}}}`,
			`{"id":2,"result":{"data":[{"id":"turn","status":"`+status+`","items":[`+start+`,`+strings.Join(items, ",")+`]}]}}`,
			`{"id":3,"result":{"data":[]}}`)
		snap, err := s.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	for _, tc := range []struct {
		status, want string
		items        []string
	}{
		{"inProgress", "", []string{question}},
		{"interrupted", "", []string{question, user(answer), update}},
		{"completed", "", []string{question, user(answer), update}},
		{"completed", "", []string{strings.Replace(update, `"final_answer"`, "null", 1)}},
		{"completed", "done", []string{question, user(answer), `{"type":"agentMessage","phase":"final_answer","text":"done"}`}},
		{"completed", "done", []string{question, user(answer), `{"type":"agentMessage","phase":null,"text":"done"}`}},
	} {
		snap := read(t, tc.status, tc.items...)
		if snap.Final != tc.want || len(snap.Inputs) != 1 || snap.Inputs[0] != (agent.Input{ClientID: "local", Text: "work"}) {
			t.Errorf("%s: got %+v, want final %q with original input", tc.status, snap, tc.want)
		}
	}
	for _, items := range [][]string{
		{question, user("yes")},
		{update, user(answer)},
		{question, user(answer), user(answer)},
		{question, user(strings.Replace(answer, "call_1", "other", 1))},
		{question, user(strings.Replace(answer, "Proceed?", "Other?", 1))},
		{question, user(answer + "another task")},
		{question, user(answer), user("another task")},
	} {
		if snap := read(t, "interrupted", items...); len(snap.Inputs) != 2 {
			t.Errorf("local takeover lost: %+v", snap)
		}
	}
}
