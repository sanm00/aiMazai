package feishu

import (
	"encoding/json"
	"testing"
)

func TestRejectIncompleteMemberList(t *testing.T) {
	for _, extra := range []string{
		`"has_more":true`, `"page_token":"next"`, `"user_total":2`,
		`"truncations":[{"limit":1,"member_type":"user"}]`,
	} {
		var m memberList
		body := `{"chat_id":"oc_team","users":[{"member_id":"ou_one1","name":"A"}],` + extra + `}`
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatal(err)
		}
		if ids, err := m.resolve("oc_team", []string{"A"}); ids != nil || err == nil || err.Code != "MEMBER_LOOKUP_FAILED" {
			t.Fatalf("%s: %v %v", extra, ids, err)
		}
	}
}

func TestRejectUnverifiedMemberList(t *testing.T) {
	for _, m := range []memberList{
		{Chat: "oc_team"},
		{Chat: "oc_other", Users: []groupMember{{Name: "A", ID: "ou_one1"}}},
		{Chat: "oc_team", Users: []groupMember{{Name: "A", ID: "all"}}},
		{Chat: "oc_team", Users: []groupMember{{Name: "A", ID: "ou_one1"}, {ID: "ou_two2"}}},
		{Chat: "oc_team", Users: []groupMember{{Name: "A", ID: "ou_one1", Type: "user_id"}}},
	} {
		if ids, err := m.resolve("oc_team", []string{"A"}); ids != nil || err == nil || err.Code != "MEMBER_LOOKUP_FAILED" {
			t.Fatal(m, ids, err)
		}
	}
}
