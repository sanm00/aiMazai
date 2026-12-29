package dsh

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerifySingleUseAndSessionBound(t *testing.T) {
	a := new(Adapter)
	a.tickets.Store("test", "active")
	for _, tc := range []struct {
		id   string
		want int
	}{{"other", 403}, {"active", 204}, {"active", 403}} {
		w := httptest.NewRecorder()
		a.Verify(w, httptest.NewRequest("POST", VerifyPath, strings.NewReader(`{"Version":1,"Op":"open","Session":"`+tc.id+`","Ticket":"test"}`)))
		if w.Code != tc.want {
			t.Fatal(w.Code, tc)
		}
	}
}
